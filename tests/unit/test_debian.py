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
    fake_run({("apt-file", r".*/pkgconfig/gtk4\.pc$"): "libgtk-4-dev\n"})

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


def test_installed_and_archive_packages_are_merged(mocker, fake_run):
    mocker.patch("shutil.which", return_value="/usr/bin/apt-file")
    fake_run(
        {
            ("dpkg-query", "*/libmpfr.so"): "libother-dev: /usr/lib/libmpfr.so\n",
            ("dpkg-query", "*/libmpfr.a"): "",
            ("apt-file", r".*/libmpfr\.so$"): "libmpfr-dev\n",
        }
    )

    assert debian.find_packages("mpfr", "library") == ["libmpfr-dev", "libother-dev"]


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
