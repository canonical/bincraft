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
"""Unit tests for Meson introspection."""

import json
import subprocess

import pytest
from bincraft.plugins import meson_introspect
from craft_cli import CraftError

OUTPUT = {
    "projectinfo": {
        "descriptive_name": "calc",
        "version": "1.2",
        "license": ["GPL-3.0-or-later"],
        "subprojects": [{"name": "sub", "version": "1", "descriptive_name": "sub"}],
    },
    "dependencies": [
        {"name": "glib-2.0", "required": True, "version": [">=2.70"]},
        {"name": "zlib", "required": False, "conditional": True},
    ],
    "buildoptions": [
        {"name": "foo", "type": "boolean", "value": True, "section": "user"},
        {
            "name": "backend",
            "type": "combo",
            "value": "ninja",
            "section": "core",
            "choices": ["ninja", "vs"],
        },
    ],
}


def _completed(stdout):
    return subprocess.CompletedProcess([], 0, stdout=stdout, stderr="")


def test_introspect_source(mocker, tmp_path):
    run = mocker.patch("subprocess.run", return_value=_completed(json.dumps(OUTPUT)))

    result = meson_introspect.introspect_source(tmp_path)

    assert run.call_args.args[0] == [
        "meson",
        "introspect",
        str(tmp_path / "meson.build"),
        "--projectinfo",
        "--dependencies",
        "--buildoptions",
    ]
    assert result.project.name == "calc"
    assert result.project.subprojects == ("sub",)
    assert [d.name for d in result.dependencies] == ["glib-2.0", "zlib"]
    assert result.dependencies[0].version == (">=2.70",)
    assert not result.dependencies[1].required
    assert [o.name for o in result.user_options] == ["foo"]
    assert result.options[1].choices == ("ninja", "vs")


def test_meson_missing(mocker, tmp_path):
    mocker.patch("subprocess.run", side_effect=FileNotFoundError)

    with pytest.raises(CraftError, match="'meson' is not installed"):
        meson_introspect.introspect_source(tmp_path)


def test_meson_failure(mocker, tmp_path):
    mocker.patch(
        "subprocess.run",
        side_effect=subprocess.CalledProcessError(1, "meson", stderr="boom"),
    )

    with pytest.raises(CraftError, match="introspect failed") as exc:
        meson_introspect.introspect_source(tmp_path)

    assert exc.value.details == "boom"


def test_invalid_json(mocker, tmp_path):
    mocker.patch("subprocess.run", return_value=_completed("nope"))

    with pytest.raises(CraftError, match="invalid JSON"):
        meson_introspect.introspect_source(tmp_path)


def test_required_unknown(mocker, tmp_path):
    output = {
        "dependencies": [
            {"name": "sdl2", "required": "unknown"},
            {"name": "zlib", "required": False},
        ]
    }
    mocker.patch("subprocess.run", return_value=_completed(json.dumps(output)))

    deps = meson_introspect.introspect_source(tmp_path).dependencies

    assert [(d.name, d.required) for d in deps] == [("sdl2", None), ("zlib", False)]
