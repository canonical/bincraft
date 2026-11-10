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

    assert run.call_args_list[0].args[0] == [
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


def test_kind_only_comes_from_the_sources(mocker, tmp_path):
    output = {"dependencies": [{"name": "zlib", "type": "pkg-config"}]}
    mocker.patch("subprocess.run", return_value=_completed(json.dumps(output)))
    mocker.patch(
        "bincraft.plugins.meson_introspect._scan_ast",
        return_value=meson_introspect._AstLookups(),
    )

    deps = meson_introspect.introspect_source(tmp_path).dependencies

    assert [(d.name, d.kind) for d in deps] == [("zlib", "unknown")]


def _call(names, kind="unknown", *, literal=True, required=True):
    return meson_introspect._DependencyCall(
        names=tuple(names), kind=kind, required=required, literal=literal
    )


def _lookups(*calls):
    return meson_introspect._AstLookups(dependencies=list(calls))


def test_calls_complete_the_dependencies_in_order():
    lookups = _lookups(
        _call(["a"], "cmake"),
        _call(["x", "y"], literal=False),
        _call(["b"], "config-tool"),
    )
    deps = (
        meson_introspect.MesonDependency("a"),
        meson_introspect.MesonDependency("unknown", required=False),
        meson_introspect.MesonDependency("b"),
    )

    result = lookups.apply_to(deps)

    assert [(d.name, d.kind, d.required) for d in result] == [
        ("a", "cmake", True),
        ("x", "unknown", False),
        ("y", "unknown", False),
        ("b", "config-tool", True),
    ]


def test_calls_that_meson_did_not_report_are_added():
    lookups = _lookups(
        _call(["skipped"], "cmake", required=None),
        _call(["a"]),
        _call([], literal=False),
        _call(["tail"]),
    )

    result = lookups.apply_to((meson_introspect.MesonDependency("a"),))

    assert [(d.name, d.kind, d.required, d.conditional) for d in result] == [
        ("skipped", "cmake", None, True),
        ("a", "unknown", True, False),
        ("tail", "unknown", True, True),
    ]


def test_dependencies_without_a_matching_call_are_kept():
    lookups = _lookups(_call(["a"], "cmake"))
    deps = (
        meson_introspect.MesonDependency("pre-solo"),
        meson_introspect.MesonDependency("a"),
    )

    result = lookups.apply_to(deps)

    assert [(d.name, d.kind) for d in result] == [
        ("pre-solo", "unknown"),
        ("a", "cmake"),
    ]


def test_unknown_names_do_not_take_literal_calls():
    lookups = _lookups(_call(["a"], "cmake"), _call(["b", "c"], literal=False))

    result = lookups.apply_to((meson_introspect.MesonDependency("unknown"),))

    assert [(d.name, d.conditional) for d in result] == [
        ("a", True),
        ("b", False),
        ("c", False),
    ]


def test_read_build_info(tmp_path):
    info = tmp_path / "meson-info"
    info.mkdir()
    (info / "intro-installed.json").write_text('{"/b/app": "/usr/bin/app"}')
    (info / "intro-install_plan.json").write_text("not json")

    result = meson_introspect.read_build_info(
        tmp_path, "installed", "install_plan", "dependencies"
    )

    assert result == {"installed": {"/b/app": "/usr/bin/app"}}


@pytest.mark.parametrize(
    ("lookups", "expected"),
    [
        ([("a", False), ("a", True)], {"a": True}),
        ([("a", False), ("a", None)], {"a": None}),
        ([("a", False), ("a", False)], {"a": False}),
        ([("a", None), ("b", True)], {"a": None, "b": True}),
    ],
)
def test_lookups_of_the_same_name_are_merged(lookups, expected):
    assert meson_introspect._merge_lookups(lookups) == expected
