# -*- Mode:Python; indent-tabs-mode:nil; tab-width:4 -*-
#
# Copyright 2026 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU General Public License version 3 as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License
# along with this program.  If not, see <http://www.gnu.org/licenses/>.
"""Unit tests for plugin groups."""

import pytest
from bincraft import const
from bincraft.plugins.groups import get_app_plugins
from bincraft.plugins.python_plugin import PythonPlugin
from bincraft.plugins.ruby_plugin import RubyPlugin
from craft_parts.plugins import Plugin
from craft_parts.plugins.python_plugin import PythonPlugin as BasePythonPluginV1
from craft_parts.plugins.python_v2.python_plugin import (
    PythonPlugin as BasePythonPluginV2,
)
from craft_parts.plugins.ruby_plugin import RubyPlugin as BaseRubyPlugin


@pytest.mark.parametrize(
    # Instead of testing full lists of plugins (could be very long), just make sure
    # some key plugins are or aren't present.
    ("base", "mode", "should_have", "shouldnt_have"),
    [
        pytest.param(
            "ubuntu@24.04",
            const.ProjectType.SOURCECRAFT,
            [BasePythonPluginV1],
            [BasePythonPluginV2, PythonPlugin],
            id="srccraft-python-old",
        ),
        pytest.param(
            "ubuntu@26.04",
            const.ProjectType.SOURCECRAFT,
            [BasePythonPluginV2],
            [BasePythonPluginV1, PythonPlugin],
            id="srccraft-python-new",
        ),
        pytest.param(
            None,
            const.ProjectType.BINCRAFT,
            [PythonPlugin],
            [BasePythonPluginV1, BasePythonPluginV2],
            id="bincraft-python-plugin",
        ),
        pytest.param(
            "ubuntu@24.04",
            const.ProjectType.SOURCECRAFT,
            [],
            [RubyPlugin],
            id="srccraft-ruby-plugin",
        ),
        pytest.param(
            None,
            const.ProjectType.BINCRAFT,
            [RubyPlugin],
            [BaseRubyPlugin],
            id="bincraft-ruby-plugin",
        ),
    ],
)
def test_get_app_plugins(
    base: str | None,
    mode: const.ProjectType,
    should_have: list[type[Plugin]],
    shouldnt_have: list[type[Plugin]],
) -> None:
    plugins = get_app_plugins(base, mode).values()

    for plugin in should_have:
        assert plugin in plugins

    for plugin in shouldnt_have:
        assert plugin not in plugins
