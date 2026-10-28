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
"""Integration tests for Meson introspection."""

import pathlib
import shutil

import pytest
from bincraft.plugins import meson_introspect

pytestmark = pytest.mark.skipif(
    shutil.which("meson") is None, reason="meson is not installed"
)


def test_introspect_source(tmp_path):
    (tmp_path / "meson.build").write_text(
        "project('demo', version: '1.0')\ndependency('zlib', required: false)\n"
    )
    (tmp_path / "meson_options.txt").write_text(
        "option('fast', type: 'boolean', value: true, description: 'Go fast')\n"
    )

    result = meson_introspect.introspect_source(tmp_path)

    assert result.project.name == "demo"
    assert [(d.name, d.required) for d in result.dependencies] == [("zlib", False)]
    assert [(o.name, o.value) for o in result.user_options] == [("fast", True)]


KINDS_PROJECT = pathlib.Path(__file__).parent / "data" / "meson_kinds"

KINDS_DEPENDENCIES = [
    "zlib",
    "ZLIB",
    "sdl2",
    "threads",
    "openmp",
    "dl",
    "curses",
    "boost",
    "qt5",
    "gtest",
    "sdl2",
    "foo-missing",
    "libpng",
]


def test_source_dependencies():
    result = meson_introspect.introspect_source(KINDS_PROJECT)
    by_name = {}
    for dep in result.dependencies:
        by_name.setdefault(dep.name, dep)

    assert [d.name for d in result.dependencies] == KINDS_DEPENDENCIES
    assert by_name["threads"].required is True
    assert by_name["zlib"].required is False
    assert by_name["foo-missing"].has_fallback
    assert by_name["libpng"].conditional
    assert result.dependencies[10].required is None
    assert result.dependencies[10].version == (">=2.0",)
