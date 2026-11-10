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
"""Unit tests for reading what meson knows."""

import json
import subprocess

import pytest
from bincraft.plugins import meson_data

DATA = {
    "defaults": {
        "c": ["cc", "gcc", "clang"],
        "cpp": ["c++", "g++", "clang++"],
        "vala": ["valac"],
        "static_linker": ["ar", "gar"],
    },
    "env": {"c": "CC", "cpp": "CXX", "vala": "VALAC"},
}


@pytest.fixture
def compiler_data(mocker):
    return mocker.patch(
        "bincraft.plugins.meson_data.meson_compiler_data",
        return_value=(DATA["defaults"], DATA["env"]),
    )


@pytest.fixture
def installed(mocker):
    """Provide the programs that are in the PATH."""
    programs: set[str] = set()
    mocker.patch(
        "shutil.which",
        side_effect=lambda name: f"/usr/bin/{name}" if name in programs else None,
    )
    return programs


def test_candidates_are_those_of_meson(compiler_data, installed):
    assert meson_data.missing_compilers(["c", "vala"], {}) == {
        "c": ["cc", "gcc", "clang"],
        "vala": ["valac"],
    }


def test_nothing_is_missing_when_a_candidate_is_installed(compiler_data, installed):
    installed.add("clang")

    assert meson_data.missing_compilers(["c", "vala"], {}) == {"vala": ["valac"]}


def test_the_environment_replaces_the_candidates(compiler_data, installed):
    environ = {"CC": "clang -m32", "VALAC": ""}

    assert meson_data.missing_compilers(["c", "vala"], environ) == {
        "c": ["clang"],
        "vala": ["valac"],
    }


def test_an_environment_compiler_that_is_installed_is_enough(compiler_data, installed):
    installed.add("my-cc")

    assert meson_data.missing_compilers(["c"], {"CC": "my-cc"}) == {}


def test_languages_that_meson_has_no_compiler_for_are_left_out(
    compiler_data, installed
):
    assert meson_data.missing_compilers(["cobol", "static_linker"], {}) == {
        "static_linker": ["ar", "gar"]
    }


def test_languages_are_not_repeated(compiler_data, installed):
    assert list(meson_data.missing_compilers(["c", "c"], {})) == ["c"]


def _completed(stdout, returncode=0):
    return subprocess.CompletedProcess([], returncode, stdout=stdout, stderr="")


def test_compiler_data_is_read_with_the_python_of_meson(mocker, tmp_path):
    meson = tmp_path / "meson"
    meson.write_text("#!/usr/bin/python3.99\nimport mesonbuild\n")
    mocker.patch("shutil.which", return_value=str(meson))
    run = mocker.patch("subprocess.run", return_value=_completed(json.dumps(DATA)))

    defaults, env = meson_data.meson_compiler_data()

    assert (defaults, env) == (DATA["defaults"], DATA["env"])
    assert run.call_args.args[0][0] == "/usr/bin/python3.99"
    assert run.call_args.args[0][1] == "-c"


@pytest.mark.parametrize(
    ("shebang", "interpreter"),
    [
        ("#!/usr/bin/env python3", ["/usr/bin/env", "python3"]),
        ("#!/usr/bin/python3 -s", ["/usr/bin/python3", "-s"]),
        ("not a shebang", ["python3"]),
    ],
)
def test_interpreter_of_meson(mocker, tmp_path, shebang, interpreter):
    meson = tmp_path / "meson"
    meson.write_text(f"{shebang}\n")
    mocker.patch("shutil.which", return_value=str(meson))
    run = mocker.patch("subprocess.run", return_value=_completed(json.dumps(DATA)))

    meson_data.meson_compiler_data()

    assert run.call_args.args[0][: len(interpreter)] == interpreter


@pytest.mark.parametrize("failure", ["not json", None])
def test_compiler_data_is_empty_if_meson_cannot_be_read(mocker, failure):
    mocker.patch("shutil.which", return_value=None)
    if failure is None:
        mocker.patch(
            "subprocess.run", side_effect=subprocess.CalledProcessError(1, "python3")
        )
    else:
        mocker.patch("subprocess.run", return_value=_completed(failure))

    assert meson_data.meson_compiler_data() == ({}, {})


def test_dependency_data(mocker):
    mocker.patch(
        "bincraft.plugins.meson_data._read_meson",
        return_value={"dl": [], "pcap": [["pkgconfig", "libpcap"]]},
    )

    assert meson_data.meson_dependency_data() == {
        "dl": [],
        "pcap": [("pkgconfig", "libpcap")],
    }


@pytest.mark.parametrize("data", [None, [], {"pcap": [["pkgconfig"]]}])
def test_dependency_data_is_empty_if_meson_cannot_be_read(mocker, data):
    mocker.patch("bincraft.plugins.meson_data._read_meson", return_value=data)

    assert meson_data.meson_dependency_data() == {}


def test_subprojects(mocker, tmp_path):
    read = mocker.patch(
        "bincraft.plugins.meson_data._read_meson",
        return_value={
            "lib": {
                "type": "git",
                "directory": "subprojects/lib",
                "source": "https://example.com/lib.git",
                "revision": "v1",
                "patched": True,
                "present": False,
                "dependencies": ["lib"],
                "programs": ["lib-tool"],
            },
            "copylib": {
                "type": None,
                "directory": "subprojects/copylib",
                "source": None,
                "revision": None,
                "patched": False,
                "present": True,
                "dependencies": ["copylib"],
                "programs": [],
            },
        },
    )

    subprojects = meson_data.meson_subprojects(tmp_path)

    assert read.call_args.args[1:] == (str(tmp_path), "subprojects")
    lib, copylib = subprojects["lib"], subprojects["copylib"]
    assert lib.is_remote
    assert lib.programs == ("lib-tool",)
    assert lib.describe() == (
        "subproject 'lib' (git wrap of https://example.com/lib.git at v1, patched)"
    )
    assert not copylib.is_remote
    assert copylib.describe() == "subproject 'copylib', shipped in the source tree"


@pytest.mark.parametrize("data", [None, {"lib": {"type": "git"}}])
def test_subprojects_are_empty_if_meson_cannot_be_read(mocker, tmp_path, data):
    mocker.patch("bincraft.plugins.meson_data._read_meson", return_value=data)

    assert meson_data.meson_subprojects(tmp_path) == {}
