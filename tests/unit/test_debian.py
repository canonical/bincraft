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
"""Tests for the dependency to Debian package resolver."""

import subprocess
import sys

import pytest
from bincraft import debian


@pytest.fixture(autouse=True)
def no_apt_file(mocker):
    mocker.patch("shutil.which", return_value=None)


@pytest.fixture
def fake_run(mocker):
    """Patch subprocess.run to answer by executable and last argument."""
    calls = []

    def install(responses):
        def run(cmd, **kwargs):
            calls.append(cmd)
            key = (cmd[0], cmd[-1])
            if key not in responses:
                return subprocess.CompletedProcess(cmd, 1, stdout="", stderr="")
            return subprocess.CompletedProcess(cmd, 0, stdout=responses[key], stderr="")

        mocker.patch("subprocess.run", run)
        return calls

    return install


def test_installed_package(fake_run):
    fake_run(
        {
            (
                "dpkg-query",
                "*/pkgconfig/glib-2.0.pc",
            ): "libglib2.0-dev:amd64: /usr/lib/x86_64-linux-gnu/pkgconfig/glib-2.0.pc\n"
        }
    )

    assert debian.find_packages("glib-2.0", "pkgconfig") == ["libglib2.0-dev"]


def test_multiple_owners_are_sorted(fake_run):
    fake_run(
        {
            (
                "dpkg-query",
                "*/pkgconfig/foo.pc",
            ): "b-dev, a-dev: /usr/share/pkgconfig/foo.pc\n"
        }
    )

    assert debian.find_packages("foo", "pkgconfig") == ["a-dev", "b-dev"]


def test_apt_file(mocker, fake_run):
    mocker.patch("shutil.which", return_value="/usr/bin/apt-file")
    fake_run(
        {
            ("apt-file", r".*/pkgconfig/gtk4\.pc$"): (
                "libgtk-4-dev: /usr/lib/x86_64-linux-gnu/pkgconfig/gtk4.pc\n"
            )
        }
    )

    assert debian.find_packages("gtk4", "pkgconfig") == ["libgtk-4-dev"]


def test_unresolved_without_apt_file(fake_run):
    fake_run({})

    assert debian.find_packages("nope", "pkgconfig") == []


def test_invalid_name_is_not_searched(mocker):
    run = mocker.patch("subprocess.run")

    assert debian.find_packages("../etc/*", "pkgconfig") == []
    run.assert_not_called()


@pytest.mark.parametrize("kind", ["system", "builtin", "internal"])
def test_toolchain_kinds_have_no_package(mocker, kind):
    run = mocker.patch("subprocess.run")

    assert debian.find_packages("threads", kind) == []
    run.assert_not_called()


@pytest.mark.parametrize(
    ("kind", "name", "pattern", "package"),
    [
        ("cmake", "ZLIB", "*/ZLIBConfig.cmake", "zlib-cmake"),
        ("cmake", "Foo", "*/Foo-config.cmake", "foo-cmake"),
        ("config-tool", "sdl2", "*/bin/sdl2-config", "libsdl2-dev"),
        ("library", "z", "*/libz.so", "zlib1g-dev"),
        ("library", "z", "*/libz.a", "zlib1g-dev"),
        ("program", "sh", "*/bin/sh", "dash"),
        ("program", "mkfs", "*/sbin/mkfs", "util-linux"),
        ("vapi", "posix", "*/vapi/posix.vapi", "valac-0.56-vapi"),
    ],
)
def test_search_pattern_per_kind(fake_run, kind, name, pattern, package):
    fake_run({("dpkg-query", pattern): f"{package}: /some/file\n"})

    assert debian.find_packages(name, kind) == [package]


def test_unknown_kind_tries_each_kind_in_order(fake_run):
    calls = fake_run({("dpkg-query", "*/bin/sdl2-config"): "libsdl2-dev: /x\n"})

    assert debian.find_packages("sdl2") == ["libsdl2-dev"]
    assert [c[-1] for c in calls if c[0] == "dpkg-query"] == [
        "*/pkgconfig/sdl2.pc",
        "*/sdl2Config.cmake",
        "*/sdl2-config.cmake",
        "*/bin/sdl2-config",
    ]


def test_unknown_kind_stops_at_first_match(fake_run):
    calls = fake_run({("dpkg-query", "*/pkgconfig/zlib.pc"): "zlib1g-dev: /x\n"})

    assert debian.find_packages("zlib") == ["zlib1g-dev"]
    assert len(calls) == 1


def test_apt_file_regexp_for_glob(mocker, fake_run):
    mocker.patch("shutil.which", return_value="/usr/bin/apt-file")
    calls = fake_run({})

    debian.find_packages("c++", "library")

    regexps = [c[-1] for c in calls if c[0] == "apt-file"]
    assert regexps == [r".*/libc\+\+\.so$", r".*/libc\+\+\.a$"]


def test_installed_packages_elsewhere_are_not_enough(mocker, fake_run):
    mocker.patch("shutil.which", return_value="/usr/bin/apt-file")
    fake_run(
        {
            ("dpkg-query", "*/libmpfr.so"): "vendor-sdk: /opt/vendor/lib/libmpfr.so\n",
            ("apt-file", r".*/libmpfr\.so$"): (
                "libmpfr-dev: /usr/lib/x86_64-linux-gnu/libmpfr.so\n"
            ),
        }
    )

    assert debian.find_packages("mpfr", "library", arch_triplet=TRIPLET) == [
        "libmpfr-dev"
    ]


def _simulate(mocker, conflicts):
    """Make apt-get fail when it is asked to install a conflicting set."""
    calls = []

    def run(cmd, **kwargs):
        calls.append(cmd)
        requested = set(cmd[cmd.index("install") + 1 :])
        failed = [c for c in conflicts if c <= requested]
        if failed:
            raise subprocess.CalledProcessError(
                100, cmd, stderr="Error: Unable to satisfy dependencies.\n"
            )
        return subprocess.CompletedProcess(cmd, 0, stdout="", stderr="")

    mocker.patch("subprocess.run", run)
    return calls


def test_select_installable_keeps_everything_without_conflicts(mocker):
    calls = _simulate(mocker, [])

    selection = debian.select_installable(["b-dev", "a-dev"])

    assert selection.selected == ["b-dev", "a-dev"]
    assert selection.rejected == {}
    assert calls[-1] == [
        "apt-get",
        "--simulate",
        "--quiet",
        "--no-install-recommends",
        "install",
        "b-dev",
        "a-dev",
    ]


def test_select_installable_rejects_uninstallable_package(mocker):
    _simulate(mocker, [{"broken-dev"}])

    selection = debian.select_installable(["a-dev", "broken-dev", "c-dev"])

    assert selection.selected == ["a-dev", "c-dev"]
    assert selection.rejected == {
        "broken-dev": "Error: Unable to satisfy dependencies."
    }


def test_select_installable_rejects_conflicting_package(mocker):
    _simulate(mocker, [{"a-dev", "b-dev"}])

    selection = debian.select_installable(["a-dev", "b-dev", "c-dev"])

    assert selection.selected == ["a-dev", "c-dev"]
    assert list(selection.rejected) == ["b-dev"]


def test_select_installable_ignores_duplicates(mocker):
    _simulate(mocker, [])

    assert debian.select_installable(["a-dev", "a-dev"]).selected == ["a-dev"]


def test_select_installable_without_apt_get(mocker):
    mocker.patch("subprocess.run", side_effect=FileNotFoundError)

    selection = debian.select_installable(["a-dev"])

    assert selection.selected == []
    assert list(selection.rejected) == ["a-dev"]


TRIPLET = "x86_64-linux-gnu"


@pytest.mark.parametrize(
    ("kind", "name", "pattern", "files", "expected"),
    [
        (
            "library",
            "z",
            "*/libz.so",
            {
                "zlib1g-dev": "/usr/lib/x86_64-linux-gnu/libz.so",
                "libc-merged-dev": "/lib/x86_64-linux-gnu/libz.so",
                "libplain-dev": "/usr/lib/libz.so",
                "lib32z1-dev": "/usr/lib32/libz.so",
                "libx32z1-dev": "/usr/libx32/libz.so",
                "libz-i386-dev": "/usr/lib/i386-linux-gnu/libz.so",
                "libz-mingw-w64-dev": "/usr/x86_64-w64-mingw32/lib/libz.so",
                "vendor-sysdeps": "/opt/rocm/lib/libz.so",
            },
            ["libc-merged-dev", "zlib1g-dev", "libplain-dev"],
        ),
        (
            "pkgconfig",
            "zlib",
            "*/pkgconfig/zlib.pc",
            {
                "zlib1g-dev": "/usr/lib/x86_64-linux-gnu/pkgconfig/zlib.pc",
                "zlib-data": "/usr/share/pkgconfig/zlib.pc",
                "libz-i386-dev": "/usr/lib/i386-linux-gnu/pkgconfig/zlib.pc",
                "libz-mingw-w64-dev": "/usr/x86_64-w64-mingw32/lib/pkgconfig/zlib.pc",
            },
            ["zlib1g-dev", "zlib-data"],
        ),
        (
            "program",
            "sh",
            "*/bin/sh",
            {
                "dash": "/usr/bin/sh",
                "bash": "/bin/sh",
                "klibc-utils": "/usr/lib/klibc/bin/sh",
            },
            ["bash", "dash"],
        ),
        (
            "cmake",
            "Foo",
            "*/FooConfig.cmake",
            {
                "libfoo-dev": "/usr/lib/x86_64-linux-gnu/cmake/Foo/FooConfig.cmake",
                "foo-data": "/usr/share/Foo/FooConfig.cmake",
                "libfoo-i386-dev": "/usr/lib/i386-linux-gnu/cmake/Foo/FooConfig.cmake",
            },
            ["libfoo-dev", "foo-data"],
        ),
    ],
)
def test_results_are_limited_to_the_target_triplet(
    fake_run, kind, name, pattern, files, expected
):
    fake_run(
        {
            (
                "dpkg-query",
                pattern,
            ): "".join(f"{pkg}: {path}\n" for pkg, path in files.items())
        }
    )

    assert debian.find_packages(name, kind, arch_triplet=TRIPLET) == expected


def test_foreign_results_do_not_stop_the_search(fake_run):
    fake_run(
        {
            (
                "dpkg-query",
                "*/pkgconfig/sdl2.pc",
            ): "libsdl2-i386-dev: /usr/lib/i386-linux-gnu/pkgconfig/sdl2.pc\n",
            ("dpkg-query", "*/bin/sdl2-config"): "libsdl2-dev: /usr/bin/sdl2-config\n",
        }
    )

    assert debian.find_packages("sdl2", arch_triplet=TRIPLET) == ["libsdl2-dev"]


def test_diversions_are_not_packages(fake_run):
    fake_run(
        {
            ("dpkg-query", "*/bin/sh"): (
                "diversion by dash from: /usr/bin/sh\n"
                "diversion by dash to: /usr/bin/sh.distrib\n"
                "dash: /usr/bin/sh\n"
            )
        }
    )

    assert debian.find_packages("sh", "program", arch_triplet=TRIPLET) == ["dash"]


def test_apt_file_results_are_limited_to_the_target_triplet(mocker, fake_run):
    mocker.patch("shutil.which", return_value="/usr/bin/apt-file")
    fake_run(
        {
            ("apt-file", r".*/libz\.so$"): (
                "zlib1g-dev: /usr/lib/x86_64-linux-gnu/libz.so\n"
                "lib32z1-dev: /usr/lib32/libz.so\n"
            ),
        }
    )

    assert debian.find_packages("z", "library", arch_triplet=TRIPLET) == ["zlib1g-dev"]


def test_target_triplet_directories_are_preferred(fake_run):
    fake_run(
        {
            (
                "dpkg-query",
                "*/libz.so",
            ): "a-dev: /usr/lib/libz.so\nb-dev: /lib/x86_64-linux-gnu/libz.so\nc-dev: /usr/lib/x86_64-linux-gnu/libz.so\nd-dev: /usr/lib/libz.so\n"
        }
    )

    assert debian.find_packages("z", "library", arch_triplet=TRIPLET) == [
        "b-dev",
        "c-dev",
        "a-dev",
        "d-dev",
    ]


def test_select_installable_tries_everything_at_once_first(mocker):
    calls = _simulate(mocker, [])

    debian.select_installable(["a-dev", "b-dev", "c-dev"])

    assert len(calls) == 1


def test_select_installable_without_candidates(mocker):
    calls = _simulate(mocker, [])

    assert debian.select_installable([]) == debian.Selection([], {})
    assert calls == []


@pytest.mark.parametrize(
    ("targets", "updated"),
    [
        ("Packages\nTranslations\n", True),
        ("Packages\nContents-deb\n", False),
        ("Packages\nContents-deb-legacy\n", False),
    ],
)
def test_contents_index_is_fetched_only_when_missing(mocker, targets, updated):
    mocker.patch("shutil.which", return_value="/usr/bin/apt-file")
    run = mocker.patch(
        "subprocess.run",
        return_value=subprocess.CompletedProcess([], 0, stdout=targets, stderr=""),
    )

    debian.ensure_contents_index()

    calls = [c.args[0] for c in run.call_args_list]
    assert calls[0][:2] == ["apt-get", "indextargets"]
    assert (["apt-file", "update"] in calls) is updated
    if updated:
        assert run.call_args_list[-1].kwargs["stdout"] is sys.stderr


def test_contents_index_without_apt_file(mocker):
    run = mocker.patch("subprocess.run")

    debian.ensure_contents_index()

    run.assert_not_called()


def test_installed_packages_are_enough(mocker, fake_run):
    mocker.patch("shutil.which", return_value="/usr/bin/apt-file")
    calls = fake_run(
        {
            ("dpkg-query", "*/bin/cp"): "coreutils-from-gnu: /usr/bin/cp\n",
            ("apt-file", r".*/bin/cp$"): (
                "coreutils-from-gnu: /usr/bin/cp\ncoreutils-from-uutils: /usr/bin/cp\n"
            ),
        }
    )

    assert debian.find_packages("cp", "program", arch_triplet=TRIPLET) == [
        "coreutils-from-gnu"
    ]
    assert not any(c[0] == "apt-file" for c in calls)
