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
"""Unit tests for the Bincraft meson plugin."""

import json
import pathlib
import sys

import pytest
from bincraft.plugins.meson_plugin import MesonPlugin
from craft_parts import Part, PartInfo, ProjectInfo


@pytest.fixture
def part_info(tmp_path):
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )
    part_info.arch_triplet_build_for = (  # ty: ignore[unresolved-attribute]
        "my-arch-triplet"
    )
    return part_info


def _plugin(part_info, **extra):
    properties = MesonPlugin.properties_class.unmarshal({"source": ".", **extra})
    return MesonPlugin(properties=properties, part_info=part_info)


def test_build_packages(part_info):
    assert _plugin(part_info).get_build_packages() == {
        "apt-file",
        "meson",
        "ninja-build",
        "pkgconf",
    }


def test_build_packages_without_dependency_resolution(part_info):
    plugin = _plugin(part_info, **{"meson-resolve-dependencies": False})

    assert plugin.get_build_packages() == {"meson", "ninja-build", "pkgconf"}


SETUP_LINE = (
    'meson setup "${CRAFT_PART_BUILD}/_meson" "${CRAFT_PART_SRC_WORK}" '
    "--backend=ninja --wrap-mode=nofallback --prefix=/usr --bindir=bin --sbindir=sbin "
    "--libdir=lib/my-arch-triplet --libexecdir=libexec "
    "--includedir=include --datadir=share --sysconfdir=/etc "
    "--localstatedir=/var"
)


def test_get_build_commands(part_info):
    assert _plugin(part_info).get_build_commands() == [
        (
            f'packages=$("{sys.executable}" -m bincraft.plugins.meson_deps '
            '"${CRAFT_PART_SRC_WORK}" --arch-triplet my-arch-triplet)'
        ),
        (
            '[ -z "${packages}" ] || '
            "apt-get install --yes --no-install-recommends ${packages}"
        ),
        SETUP_LINE,
        'meson compile -C "${CRAFT_PART_BUILD}/_meson"',
        'meson install -C "${CRAFT_PART_BUILD}/_meson" --destdir "${CRAFT_PART_INSTALL}"',
    ]


def test_vendored_subprojects_are_passed_on(part_info):
    plugin = _plugin(part_info, **{"meson-vendored-subprojects": ["a", "b c"]})

    assert plugin.get_build_commands()[0].endswith(
        "--arch-triplet my-arch-triplet --vendor a --vendor 'b c')"
    )


def test_get_build_commands_without_dependency_resolution(part_info):
    plugin = _plugin(part_info, **{"meson-resolve-dependencies": False})

    assert plugin.get_build_commands() == [
        SETUP_LINE,
        'meson compile -C "${CRAFT_PART_BUILD}/_meson"',
        'meson install -C "${CRAFT_PART_BUILD}/_meson" --destdir "${CRAFT_PART_INSTALL}"',
    ]


def test_meson_parameters(part_info):
    plugin = _plugin(part_info, **{"meson-parameters": ["-Dfoo=bar", "-Dbaz=true"]})

    setup = next(c for c in plugin.get_build_commands() if c.startswith("meson setup"))
    assert setup.endswith("--localstatedir=/var -Dfoo=bar -Dbaz=true")


def test_meson_parameters_are_quoted(part_info):
    plugin = _plugin(part_info, **{"meson-parameters": ["-Dname=a b", "-Dx=$HOME"]})

    setup = next(c for c in plugin.get_build_commands() if "--localstatedir" in c)
    assert setup.endswith("--localstatedir=/var '-Dname=a b' '-Dx=$HOME'")


PRIMED = {
    "usr/bin/gnome-calculator",
    "usr/bin/gcalccmd",
    "usr/sbin/admin-tool",
    "usr/libexec/gnome-calculator-search-provider",
    "usr/lib/x86_64-linux-gnu/libgcalc-2.so.1",
    "usr/lib/x86_64-linux-gnu/libgcalc-2.so.1.0.0",
    "usr/lib/x86_64-linux-gnu/libgcalc-2.so",
    "usr/lib/x86_64-linux-gnu/libstatic.a",
    "usr/lib/x86_64-linux-gnu/girepository-1.0/GCalc-2.typelib",
    "usr/lib/x86_64-linux-gnu/libweston-15/drm-backend.so",
    "usr/lib/x86_64-linux-gnu/pkgconfig/gcalc-2.pc",
    "usr/lib/x86_64-linux-gnu/cmake/GCalc/GCalcConfig.cmake",
    "usr/include/gcalc-2/gcalc.h",
    "usr/include/gcalc-2/sub/more.h",
    "usr/share/pkgconfig/other.pc",
    "usr/share/gir-1.0/GCalc-2.gir",
    "usr/share/vala/vapi/gcalc-2.vapi",
    "usr/share/applications/org.gnome.Calculator.desktop",
    "usr/share/icons/hicolor/scalable/apps/org.gnome.Calculator.svg",
    "usr/share/locale/fr/LC_MESSAGES/gnome-calculator.mo",
    "usr/share/glib-2.0/schemas/org.gnome.calculator.gschema.xml",
    "usr/share/standalone-file",
    "usr/share/help/C/gnome-calculator/index.page",
    "usr/share/man/man1/gcalccmd.1",
    "usr/share/doc/gnome-calculator/README",
    "usr/share/devhelp/books/GCalc-2/GCalc.html",
    "etc/gnome-calculator/calculator.conf",
    "opt/vendor/tool",
}

EXPECTED_SLICES = {
    "bins": [
        "/usr/bin/gcalccmd",
        "/usr/bin/gnome-calculator",
        "/usr/libexec/gnome-calculator-search-provider",
        "/usr/sbin/admin-tool",
    ],
    "libs": [
        "/usr/lib/x86_64-linux-gnu/girepository-1.0/GCalc-2.typelib",
        "/usr/lib/x86_64-linux-gnu/libgcalc-2.so.1",
        "/usr/lib/x86_64-linux-gnu/libgcalc-2.so.1.0.0",
        "/usr/lib/x86_64-linux-gnu/libweston-15/drm-backend.so",
    ],
    "dev": [
        "/usr/include/**",
        "/usr/lib/x86_64-linux-gnu/cmake/**",
        "/usr/lib/x86_64-linux-gnu/libgcalc-2.so",
        "/usr/lib/x86_64-linux-gnu/libstatic.a",
        "/usr/lib/x86_64-linux-gnu/pkgconfig/gcalc-2.pc",
        "/usr/share/gir-1.0/**",
        "/usr/share/pkgconfig/other.pc",
        "/usr/share/vala/**",
    ],
    "data": [
        "/opt/vendor/tool",
        "/usr/share/applications/**",
        "/usr/share/glib-2.0/**",
        "/usr/share/icons/**",
        "/usr/share/locale/**",
        "/usr/share/standalone-file",
    ],
    "doc": [
        "/usr/share/devhelp/**",
        "/usr/share/doc/**",
        "/usr/share/help/**",
        "/usr/share/man/**",
    ],
    "config": ["/etc/**"],
}


def _paths(files):
    return {pathlib.PurePosixPath(f) for f in files}


def test_get_slices():
    slices = MesonPlugin.get_slices(_paths(PRIMED), "my-part", is_multi_part=False)

    assert {name: sorted(s.contents) for name, s in slices.items()} == EXPECTED_SLICES
    assert all(value is None for s in slices.values() for value in s.contents.values())


def test_get_slices_of_a_part_in_a_multi_part_project():
    slices = MesonPlugin.get_slices(_paths(PRIMED), "my-part", is_multi_part=True)

    assert set(slices) == {f"{name}-my-part" for name in EXPECTED_SLICES}


def test_get_slices_leaves_out_empty_slices():
    primed = _paths({"usr/bin/tool"})

    slices = MesonPlugin.get_slices(primed, "my-part", is_multi_part=False)

    assert list(slices) == ["bins"]


LIBDIR = "usr/lib/x86_64-linux-gnu"


def _write_install_plan(build_dir, files):
    """Write the introspection data of an install, given {destination: tag}."""
    info = build_dir / "_meson" / "meson-info"
    info.mkdir(parents=True)
    installed = {f"/build/{i}": dest for i, dest in enumerate(files)}
    plan = {
        "targets": {
            f"/build/{i}": {"destination": dest, "tag": tag}
            for i, (dest, tag) in enumerate(files.items())
        }
    }
    (info / "intro-installed.json").write_text(json.dumps(installed))
    (info / "intro-install_plan.json").write_text(json.dumps(plan))


def _slices_with_tags(tmp_path, tags):
    _write_install_plan(tmp_path, {f"/{path}": tag for path, tag in tags.items()})
    return MesonPlugin.get_slices_from_build(
        _paths(tags), "my-part", is_multi_part=False, build_dir=tmp_path
    )


def test_install_tags(tmp_path):
    _write_install_plan(
        tmp_path, {"/usr/bin/tool": "runtime", "/usr/share/x": None, "/usr/y": "doc"}
    )

    tags = MesonPlugin._read_install_tags(tmp_path)

    assert tags == {"/usr/bin/tool": "runtime", "/usr/share/x": None, "/usr/y": "doc"}


def test_install_tags_without_build_data(tmp_path):
    assert MesonPlugin._read_install_tags(tmp_path) == {}


def test_install_tags_with_invalid_build_data(tmp_path):
    info = tmp_path / "_meson" / "meson-info"
    info.mkdir(parents=True)
    (info / "intro-installed.json").write_text("not json")
    (info / "intro-install_plan.json").write_text("{}")

    assert MesonPlugin._read_install_tags(tmp_path) == {}


def test_slices_from_build_without_build_data(tmp_path):
    slices = MesonPlugin.get_slices_from_build(
        _paths(PRIMED), "my-part", is_multi_part=False, build_dir=tmp_path
    )

    assert {name: sorted(s.contents) for name, s in slices.items()} == EXPECTED_SLICES


def test_runtime_modules_are_libs_even_if_they_look_like_dev_links(tmp_path):
    slices = _slices_with_tags(
        tmp_path,
        {f"{LIBDIR}/libplugin.so": "runtime", f"{LIBDIR}/libx.so.1": "runtime"},
    )

    assert {n: sorted(s.contents) for n, s in slices.items()} == {
        "libs": [f"/{LIBDIR}/libplugin.so", f"/{LIBDIR}/libx.so.1"]
    }


def test_links_that_meson_does_not_tag_are_dev_files(tmp_path):
    slices = _slices_with_tags(
        tmp_path, {f"{LIBDIR}/libx.so.1.0": "runtime", f"{LIBDIR}/libx.so": None}
    )

    assert {n: sorted(s.contents) for n, s in slices.items()} == {
        "libs": [f"/{LIBDIR}/libx.so.1.0"],
        "dev": [f"/{LIBDIR}/libx.so"],
    }


def test_devel_files_are_dev_wherever_they_are(tmp_path):
    slices = _slices_with_tags(
        tmp_path,
        {
            "usr/share/odd/generated.txt": "devel",
            "usr/share/odd/other.txt": None,
            "usr/share/applications/a.desktop": "runtime",
        },
    )

    assert {n: sorted(s.contents) for n, s in slices.items()} == {
        "dev": ["/usr/share/odd/generated.txt"],
        "data": ["/usr/share/applications/**", "/usr/share/odd/other.txt"],
    }


@pytest.mark.parametrize(
    ("tag", "path", "expected"),
    [
        ("doc", "usr/share/odd/README", "doc"),
        ("man", "usr/share/odd/page.1", "doc"),
        ("i18n", f"{LIBDIR}/foo/messages.mo", "data"),
        ("tests", "usr/libexec/installed-tests/foo/test-a", "tests"),
        ("devel", f"{LIBDIR}/foo/extra.h", "dev"),
        ("systemtap", "usr/share/systemtap/tapset/a.stp", "data"),
    ],
)
def test_tags_choose_the_slice(tmp_path, tag, path, expected):
    slices = _slices_with_tags(tmp_path, {path: tag})

    assert list(slices) == [expected]


def test_tagged_slices_in_a_multi_part_project(tmp_path):
    _write_install_plan(tmp_path, {"/usr/libexec/installed-tests/a": "tests"})

    slices = MesonPlugin.get_slices_from_build(
        _paths({"usr/libexec/installed-tests/a"}),
        "my-part",
        is_multi_part=True,
        build_dir=tmp_path,
    )

    assert list(slices) == ["tests-my-part"]


def test_tag_of_a_directory_applies_to_its_files(tmp_path):
    info = tmp_path / "_meson" / "meson-info"
    info.mkdir(parents=True)
    (info / "intro-installed.json").write_text(
        json.dumps({"/src/subdir": "/usr/share/odd"})
    )
    (info / "intro-install_plan.json").write_text(
        json.dumps({"install_subdirs": {"/src/subdir": {"tag": "doc"}}})
    )

    slices = MesonPlugin.get_slices_from_build(
        _paths({"usr/share/odd/a", "usr/share/odd/deep/b"}),
        "my-part",
        is_multi_part=False,
        build_dir=tmp_path,
    )

    assert {n: sorted(s.contents) for n, s in slices.items()} == {
        "doc": ["/usr/share/odd/a", "/usr/share/odd/deep/b"]
    }


def test_files_of_vendored_subprojects_have_their_own_slice(tmp_path):
    info = tmp_path / "_meson" / "meson-info"
    info.mkdir(parents=True)
    (info / "intro-installed.json").write_text(
        json.dumps(
            {
                "/b/app": "/usr/bin/app",
                "/b/libcopy.so.1": f"/{LIBDIR}/libcopy.so.1",
                "/s/copy-data": "/usr/share/copylib",
            }
        )
    )
    (info / "intro-install_plan.json").write_text(
        json.dumps(
            {
                "targets": {
                    "/b/app": {"tag": "runtime", "subproject": None},
                    "/b/libcopy.so.1": {"tag": "runtime", "subproject": "copylib"},
                },
                "install_subdirs": {
                    "/s/copy-data": {"tag": None, "subproject": "copylib"}
                },
            }
        )
    )
    primed = _paths(
        {"usr/bin/app", f"{LIBDIR}/libcopy.so.1", "usr/share/copylib/data/a.txt"}
    )

    slices = MesonPlugin.get_slices_from_build(
        primed, "my-part", is_multi_part=False, build_dir=tmp_path
    )

    assert {n: sorted(s.contents) for n, s in slices.items()} == {
        "bins": ["/usr/bin/app"],
        "vendor-copylib": [
            f"/{LIBDIR}/libcopy.so.1",
            "/usr/share/copylib/data/a.txt",
        ],
    }
