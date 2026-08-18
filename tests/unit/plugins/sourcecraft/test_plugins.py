#  This file is part of bincraft.
#
#  Copyright 2025 Canonical Ltd.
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
"""Unit tests for the general plugin functionality."""

import typing

import pytest
from bincraft import const, plugins
from bincraft.const import ProjectType
from bincraft.plugins.sourcecraft.dart_plugin import DartPlugin
from bincraft.plugins.sourcecraft.flutter_plugin import FlutterPlugin
from craft_parts.plugins.python_plugin import PythonPlugin as PythonPluginV1
from craft_parts.plugins.python_v2.python_plugin import PythonPlugin as PythonPluginV2

ALL_BASES = set(typing.get_args(const.CommonBaseStr))
V1_BASES = set(const.PYTHON_V1_BASES)
V2_BASES = ALL_BASES - V1_BASES


@pytest.mark.parametrize("v1_base", sorted(V1_BASES))
def test_get_plugins_python_v1(v1_base):
    group = plugins.get_plugin_group(v1_base, mode=ProjectType.SOURCECRAFT)
    assert group is not None
    assert group["python"] is PythonPluginV1


@pytest.mark.parametrize("v2_base", sorted(V2_BASES))
def test_get_plugins_python_v2(v2_base):
    group = plugins.get_plugin_group(v2_base, mode=ProjectType.SOURCECRAFT)
    assert group is not None
    assert group["python"] is PythonPluginV2


@pytest.mark.parametrize("base", sorted(ALL_BASES))
def test_get_plugins_dart(base):
    group = plugins.get_plugin_group(base, mode=ProjectType.BINCRAFT)
    assert group is not None
    assert group["dart"] is DartPlugin


@pytest.mark.parametrize("base", sorted(ALL_BASES))
def test_get_plugins_flutter(base):
    group = plugins.get_plugin_group(base, mode=ProjectType.BINCRAFT)
    assert group is not None
    assert group["flutter"] is FlutterPlugin
