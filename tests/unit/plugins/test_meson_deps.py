#  This file is part of bincraft.
#
#  Copyright 2026 Canonical Ltd.
#
#  This program is free software: you can redistribute it and/or modify it
#  under the terms of the GNU General Public License version 3, as
#  published by the Free Software Foundation.
#
#  This program is distributed in the hope that it will be useful, but WITHOUT
#  ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
#  SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
#  See the GNU General Public License for more details.
#
#  You should have received a copy of the GNU General Public License along
#  with this program.  If not, see <http://www.gnu.org/licenses/>.
"""Unit tests for the resolution of the packages needed by a Meson project."""

import pathlib
import subprocess
from typing import cast
from unittest.mock import MagicMock

import pytest
from bincraft import debian
from bincraft.plugins import meson_deps
from bincraft.plugins.meson_data import MesonSubproject
from bincraft.plugins.meson_introspect import (
    MesonDependency,
    MesonIntrospection,
    MesonLibrary,
    MesonProgram,
    MesonProjectInfo,
)


def _project(**kwargs):
    return MesonIntrospection(
        project=MesonProjectInfo("demo", "1", (), ()),
        dependencies=kwargs.get("dependencies", ()),
        options=(),
        libraries=kwargs.get("libraries", ()),
        programs=kwargs.get("programs", ()),
        languages=kwargs.get("languages", ()),
        subproject_calls=kwargs.get("subproject_calls", ()),
        unnamed_subproject_calls=kwargs.get("unnamed_subproject_calls", 0),
    )


@pytest.fixture(autouse=True)
def subprojects(mocker):
    """Provide the subprojects of the project, none by default."""
    found = {}
    mocker.patch("bincraft.plugins.meson_data.meson_subprojects", return_value=found)
    return found


def _subproject(name, *, remote=True, present=False, provides=()):
    return MesonSubproject(
        name=name,
        type="git" if remote else None,
        directory=f"subprojects/{name}",
        source=f"https://example.com/{name}.git" if remote else None,
        revision="v1" if remote else None,
        present=present,
        dependencies=(name, *provides),
    )


@pytest.fixture(autouse=True)
def dependency_data(mocker):
    """Provide what meson knows about the dependencies, nothing by default."""
    data = {}
    mocker.patch("bincraft.plugins.meson_data.meson_dependency_data", return_value=data)
    return data


@pytest.fixture(autouse=True)
def contents_index(mocker):
    return mocker.patch("bincraft.debian.ensure_contents_index")


@pytest.fixture
def packages(mocker):
    """Provide the packages found for each (kind, name) lookup."""
    found = {}
    mocker.patch(
        "bincraft.debian.find_packages",
        side_effect=lambda name, kind="unknown", **_: found.get((kind, name), []),
    )
    mocker.patch(
        "bincraft.debian.select_installable",
        side_effect=lambda candidates: debian.Selection(
            list(dict.fromkeys(candidates)), {}
        ),
    )
    return found


@pytest.fixture
def find_packages(packages) -> MagicMock:
    """Return the mock that the packages fixture puts in place of find_packages."""
    return cast(MagicMock, debian.find_packages)


def _resolve(
    mocker, project, arch_triplet="x86_64-linux-gnu", compilers=None, vendored=()
):
    projects = project if isinstance(project, dict) else {".": project}
    mocker.patch(
        "bincraft.plugins.meson_introspect.introspect_source",
        side_effect=lambda path: projects[str(path)],
    )
    mocker.patch(
        "bincraft.plugins.meson_data.missing_compilers",
        return_value=compilers or {},
    )
    return meson_deps.resolve_build_packages(
        pathlib.Path(), arch_triplet, vendored=vendored
    )


def test_dependencies_libraries_and_programs(mocker, packages):
    packages[("pkgconfig", "zlib")] = ["zlib1g-dev"]
    packages[("unknown", "gtk4")] = ["libgtk-4-dev"]
    packages[("library", "mpfr")] = ["libmpfr-dev"]
    packages[("program", "appstreamcli")] = ["appstream"]
    project = _project(
        dependencies=(
            MesonDependency("zlib", kind="pkgconfig"),
            MesonDependency("gtk4"),
        ),
        libraries=(MesonLibrary("mpfr"),),
        programs=(MesonProgram("appstreamcli"),),
    )

    resolution = _resolve(mocker, project)

    assert resolution.packages == [
        "zlib1g-dev",
        "libgtk-4-dev",
        "libmpfr-dev",
        "appstream",
    ]
    assert resolution.unresolved == []


def test_arch_triplet_is_passed_on(mocker, packages, find_packages):
    _resolve(mocker, _project(dependencies=(MesonDependency("zlib"),)))

    assert find_packages.call_args.kwargs == {"arch_triplet": "x86_64-linux-gnu"}


def test_toolchain_dependencies_need_no_package(mocker, packages, find_packages):
    project = _project(
        dependencies=(
            MesonDependency("threads", kind="system"),
            MesonDependency("dl", kind="builtin"),
        )
    )

    resolution = _resolve(mocker, project)

    assert resolution.packages == []
    assert resolution.unresolved == []
    find_packages.assert_not_called()


def test_required_items_without_a_package_are_missing(mocker, packages):
    project = _project(
        dependencies=(
            MesonDependency("nope"),
            MesonDependency("vendored", has_fallback=True),
            MesonDependency("optional", required=False),
            MesonDependency("feature", required=None),
            MesonDependency("in-branch", conditional=True),
            MesonDependency("unknown"),
        ),
        libraries=(MesonLibrary("nolib"), MesonLibrary("optlib", required=False)),
        programs=(MesonProgram("notool"), MesonProgram("opttool", required=None)),
    )

    resolution = _resolve(mocker, project)

    assert resolution.missing == [
        "dependency 'nope'",
        "dependency 'vendored'",
        "library 'nolib'",
        "program 'notool'",
    ]
    assert resolution.unnamed == 1
    assert resolution.unresolved == [
        "dependency 'optional'",
        "dependency 'feature'",
        "dependency 'in-branch'",
        "library 'optlib'",
        "program 'opttool'",
    ]


def test_main_fails_when_required_items_are_missing(mocker, packages, capsys):
    packages[("library", "z")] = ["zlib1g-dev"]
    mocker.patch(
        "bincraft.plugins.meson_introspect.introspect_source",
        return_value=_project(
            libraries=(MesonLibrary("z"),),
            dependencies=(MesonDependency("nope"),),
        ),
    )

    assert meson_deps.main(["."]) == 1

    out, err = capsys.readouterr()
    assert out == ""
    assert "No package provides the required dependency 'nope'." in err


def test_rejected_packages_are_reported(mocker, packages):
    packages[("pkgconfig", "sdl2")] = ["libsdl2-compat-dev", "libsdl2-dev"]
    mocker.patch(
        "bincraft.debian.select_installable",
        return_value=debian.Selection(
            ["libsdl2-compat-dev"], {"libsdl2-dev": "conflict"}
        ),
    )

    resolution = _resolve(
        mocker, _project(dependencies=(MesonDependency("sdl2", kind="pkgconfig"),))
    )

    assert resolution.packages == ["libsdl2-compat-dev"]
    assert resolution.rejected == {"libsdl2-dev": "conflict"}


def test_main_prints_packages_and_warnings(mocker, packages, capsys):
    packages[("library", "z")] = ["zlib1g-dev"]
    mocker.patch(
        "bincraft.plugins.meson_introspect.introspect_source",
        return_value=_project(
            libraries=(MesonLibrary("z"), MesonLibrary("nolib", required=False))
        ),
    )

    assert meson_deps.main([".", "--arch-triplet", "x86_64-linux-gnu"]) == 0

    out, err = capsys.readouterr()
    assert out == "zlib1g-dev\n"
    assert "Skipping the optional library 'nolib': no package provides it." in err


def test_main_reports_introspection_errors(mocker, capsys):
    from craft_cli import CraftError

    mocker.patch(
        "bincraft.plugins.meson_introspect.introspect_source",
        side_effect=CraftError("meson introspect failed.", details="boom"),
    )

    assert meson_deps.main(["."]) == 1

    assert "meson introspect failed.\nboom" in capsys.readouterr().err


def test_the_first_compiler_that_has_a_package_is_installed(mocker, packages):
    packages[("program", "gcc")] = ["gcc"]
    packages[("program", "clang")] = ["clang"]

    resolution = _resolve(
        mocker,
        _project(languages=("c",)),
        compilers={"c": ["cc", "gcc", "clang"]},
    )

    assert resolution.packages == ["gcc"]
    assert resolution.unresolved == []


def test_another_compiler_is_installed_when_the_first_has_no_package(mocker, packages):
    packages[("program", "clang")] = ["clang"]

    resolution = _resolve(
        mocker,
        _project(languages=("c",)),
        compilers={"c": ["cc", "gcc", "clang"]},
    )

    assert resolution.packages == ["clang"]


def test_compilers_without_a_package_are_reported(mocker, packages):
    resolution = _resolve(
        mocker, _project(languages=("c",)), compilers={"c": ["cc", "gcc"]}
    )

    assert resolution.packages == []
    assert resolution.missing == ["compiler for 'c'"]


def test_compilers_come_first(mocker, packages):
    packages[("program", "valac")] = ["valac"]
    packages[("pkgconfig", "zlib")] = ["zlib1g-dev"]

    resolution = _resolve(
        mocker,
        _project(
            languages=("vala",),
            dependencies=(MesonDependency("zlib", kind="pkgconfig"),),
        ),
        compilers={"vala": ["valac"]},
    )

    assert resolution.packages == ["valac", "zlib1g-dev"]


def test_compilers_are_looked_for_by_the_languages_of_the_project(mocker, packages):
    mocker.patch(
        "bincraft.plugins.meson_introspect.introspect_source",
        return_value=_project(languages=("c", "vala")),
    )
    missing = mocker.patch(
        "bincraft.plugins.meson_data.missing_compilers", return_value={}
    )

    meson_deps.resolve_build_packages(pathlib.Path())

    missing.assert_called_once_with(["c", "vala"])


def test_not_found_dependencies_are_skipped(mocker, packages, find_packages):
    resolution = _resolve(mocker, _project(dependencies=(MesonDependency(""),)))

    assert resolution.unresolved == []
    find_packages.assert_not_called()


def test_main_fetches_the_contents_index_first(mocker, packages, contents_index):
    order = []
    contents_index.side_effect = lambda: order.append("index")
    mocker.patch(
        "bincraft.plugins.meson_introspect.introspect_source",
        side_effect=lambda _: order.append("introspect") or _project(),
    )
    mocker.patch("bincraft.plugins.meson_data.missing_compilers", return_value={})

    assert meson_deps.main(["."]) == 0

    assert order == ["index", "introspect"]


def test_main_reports_index_failures(mocker, contents_index, capsys):
    contents_index.side_effect = subprocess.CalledProcessError(1, "apt-file")

    assert meson_deps.main(["."]) == 1

    assert "Cannot update the apt-file index" in capsys.readouterr().err


def test_dependencies_provided_by_the_toolchain_need_nothing(
    mocker, packages, dependency_data, find_packages
):
    dependency_data["threads"] = []

    resolution = _resolve(mocker, _project(dependencies=(MesonDependency("threads"),)))

    assert resolution.unresolved == []
    find_packages.assert_not_called()


def test_dependencies_are_looked_for_as_meson_does(
    mocker, packages, dependency_data, find_packages
):
    dependency_data["pcap"] = [("pkgconfig", "libpcap"), ("program", "pcap-config")]
    packages[("program", "pcap-config")] = ["libpcap-dev"]

    resolution = _resolve(mocker, _project(dependencies=(MesonDependency("pcap"),)))

    assert resolution.packages == ["libpcap-dev"]
    assert [c.args[:2] for c in find_packages.call_args_list] == [
        ("libpcap", "pkgconfig"),
        ("pcap-config", "program"),
    ]


def test_a_requested_method_restricts_the_lookups(
    mocker, packages, dependency_data, find_packages
):
    dependency_data["sdl2"] = [
        ("pkgconfig", "sdl2"),
        ("program", "sdl2-config"),
        ("cmake", "SDL2"),
    ]
    packages[("program", "sdl2-config")] = ["libsdl2-dev"]

    resolution = _resolve(
        mocker, _project(dependencies=(MesonDependency("sdl2", kind="config-tool"),))
    )

    assert resolution.packages == ["libsdl2-dev"]
    assert [c.args[:2] for c in find_packages.call_args_list] == [
        ("sdl2-config", "program")
    ]


def test_a_requested_method_that_meson_does_not_list_uses_the_name(
    mocker, packages, dependency_data
):
    dependency_data["zlib"] = [("pkgconfig", "zlib")]
    packages[("library", "z")] = ["unused"]
    packages[("cmake", "zlib")] = ["zlib1g-dev"]

    resolution = _resolve(
        mocker, _project(dependencies=(MesonDependency("zlib", kind="cmake"),))
    )

    assert resolution.packages == ["zlib1g-dev"]


def test_vala_libraries_are_vapis(mocker, packages):
    packages[("vapi", "posix")] = ["valac-0.56-vapi"]

    resolution = _resolve(
        mocker, _project(libraries=(MesonLibrary("posix", language="vala"),))
    )

    assert resolution.packages == ["valac-0.56-vapi"]


def test_subprojects_that_provide_a_missing_dependency_are_named(
    mocker, packages, subprojects
):
    subprojects["neatvnc"] = _subproject("neatvnc", provides=("neatvnc-1",))

    resolution = _resolve(
        mocker, _project(dependencies=(MesonDependency("neatvnc-1"),))
    )

    assert resolution.missing == [
        (
            "dependency 'neatvnc-1', which subproject 'neatvnc' "
            "(git wrap of https://example.com/neatvnc.git at v1) provides, but "
            "subprojects are not used in place of packages"
        )
    ]


def test_subproject_calls_are_refused(mocker, packages, subprojects):
    subprojects["ext"] = _subproject("ext", present=True)

    resolution = _resolve(
        mocker,
        _project(subproject_calls=("ext", "gone"), unnamed_subproject_calls=1),
    )

    assert resolution.refused == [
        (
            "subproject 'ext' (git wrap of https://example.com/ext.git at v1) is "
            "built as part of the project, which vendors it: list it in "
            "meson-vendored-subprojects to allow it"
        ),
        (
            "subproject 'gone' is built as part of the project, which vendors it: "
            "list it in meson-vendored-subprojects to allow it"
        ),
        (
            "1 subproject whose name is only known when configuring is built as "
            "part of the project"
        ),
    ]


def test_vendored_subprojects_need_their_source(mocker, packages, subprojects):
    subprojects["fetched"] = _subproject("fetched", present=False)

    resolution = _resolve(
        mocker, _project(subproject_calls=("fetched",)), vendored=("fetched",)
    )

    assert resolution.refused == [
        (
            "subproject 'fetched' (git wrap of https://example.com/fetched.git at v1) "
            "is not in the source tree, and subprojects are never downloaded"
        )
    ]


def test_vendored_subprojects_are_resolved_too(mocker, packages, subprojects):
    subprojects["copylib"] = _subproject("copylib", remote=False, present=True)
    packages[("pkgconfig", "zlib")] = ["zlib1g-dev"]
    projects = {
        ".": _project(subproject_calls=("copylib",)),
        "subprojects/copylib": _project(
            dependencies=(MesonDependency("zlib", kind="pkgconfig"),)
        ),
    }

    resolution = _resolve(mocker, projects, vendored=("copylib",))

    assert resolution.refused == []
    assert resolution.packages == ["zlib1g-dev"]


def test_subprojects_of_vendored_subprojects_need_vendoring(
    mocker, packages, subprojects
):
    subprojects["copylib"] = _subproject("copylib", remote=False, present=True)
    subprojects["inner"] = _subproject("inner", remote=False, present=True)
    projects = {
        ".": _project(subproject_calls=("copylib",)),
        "subprojects/copylib": _project(subproject_calls=("inner",)),
    }

    resolution = _resolve(mocker, projects, vendored=("copylib",))

    assert [r.split(" is ")[0] for r in resolution.refused] == [
        "subproject 'inner', shipped in the source tree"
    ]


def test_main_fails_on_refused_subprojects(mocker, subprojects, capsys):
    mocker.patch(
        "bincraft.plugins.meson_introspect.introspect_source",
        return_value=_project(subproject_calls=("ext",)),
    )
    mocker.patch("bincraft.plugins.meson_data.missing_compilers", return_value={})

    assert meson_deps.main([".", "--vendor", "other"]) == 1

    assert (
        "Refusing to build: subproject 'ext' is built as part of the project"
        in capsys.readouterr().err
    )


def test_main_passes_the_vendored_subprojects(mocker):
    resolve = mocker.patch(
        "bincraft.plugins.meson_deps.resolve_build_packages",
        return_value=meson_deps.Resolution(),
    )

    assert meson_deps.main([".", "--vendor", "a", "--vendor", "b"]) == 0

    assert resolve.call_args.kwargs == {"vendored": ["a", "b"]}
