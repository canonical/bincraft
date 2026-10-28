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
