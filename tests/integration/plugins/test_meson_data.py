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
"""Integration tests for reading what meson knows."""

import shutil

import pytest
from bincraft.plugins import meson_data

pytestmark = pytest.mark.skipif(
    shutil.which("meson") is None, reason="meson is not installed"
)


def test_compiler_data_of_meson():
    defaults, env = meson_data.meson_compiler_data()

    assert "gcc" in defaults["c"]
    assert env["c"] == "CC"


def test_nothing_is_missing_when_the_environment_names_an_installed_compiler():
    assert meson_data.missing_compilers(["c"], {"CC": "sh"}) == {}


def test_every_candidate_is_missing_when_none_is_installed():
    missing = meson_data.missing_compilers(["vala"], {"VALAC": "no-such-valac"})

    assert missing == {"vala": ["no-such-valac"]}


def test_compiler_data_without_the_environment_variables(tmp_path, monkeypatch):
    package = tmp_path / "mesonbuild"
    (package / "compilers").mkdir(parents=True)
    (package / "__init__.py").write_text("")
    (package / "envconfig.py").write_text("")
    (package / "compilers" / "__init__.py").write_text("")
    (package / "compilers" / "detect.py").write_text("defaults = {'c': ['cc']}\n")
    monkeypatch.setenv("PYTHONPATH", str(tmp_path))

    assert meson_data.meson_compiler_data() == ({"c": ["cc"]}, {})


def test_dependency_data_of_meson():
    data = meson_data.meson_dependency_data()

    assert data["threads"] == []
    assert data["dl"] == []
    assert data["pcap"][0] == ("pkgconfig", "libpcap")
    assert ("program", "sdl2-config") in data["sdl2"]
    assert "boost" not in data


def test_subprojects_of_a_project(tmp_path):
    subprojects = tmp_path / "subprojects"
    (subprojects / "copylib").mkdir(parents=True)
    (subprojects / "copylib" / "meson.build").write_text("project('copylib')\n")
    (subprojects / "fetched").mkdir()
    (subprojects / "fetched" / "meson.build").write_text("project('fetched')\n")
    (subprojects / "remote.wrap").write_text(
        "[wrap-git]\n"
        "url = https://example.com/remote.git\n"
        "revision = v1\n"
        "diff_files = remote.patch\n"
        "\n"
        "[provide]\n"
        "dependency_names = remote-1.0\n"
        "program_names = remote-tool\n"
    )
    (subprojects / "fetched.wrap").write_text(
        "[wrap-git]\nurl = https://example.com/fetched.git\nrevision = main\n"
    )
    (tmp_path / "meson.build").write_text("project('main')\n")

    found = meson_data.meson_subprojects(tmp_path)

    assert set(found) == {"copylib", "fetched", "remote"}
    assert (found["copylib"].is_remote, found["copylib"].present) == (False, True)
    assert found["copylib"].directory == "subprojects/copylib"
    assert (found["fetched"].is_remote, found["fetched"].present) == (True, True)
    remote = found["remote"]
    assert (remote.type, remote.source, remote.revision) == (
        "git",
        "https://example.com/remote.git",
        "v1",
    )
    assert remote.patched
    assert not remote.present
    assert "remote-1.0" in remote.dependencies
    assert remote.programs == ("remote-tool",)
