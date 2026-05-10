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
"""Bincraft-specific plugins."""

from __future__ import annotations

from typing import TYPE_CHECKING

from bincraft import const

if TYPE_CHECKING:
    from craft_parts.plugins.plugins import PluginType


def get_plugins(base: str | None) -> dict[str, PluginType]:
    """Get a dict of Bincraft-specific plugins for a given base."""
    from bincraft.plugins.go_plugin import GoPlugin
    from bincraft.plugins.maven_plugin import MavenPlugin
    from craft_parts.plugins.python_plugin import PythonPlugin as PythonPluginV1
    from craft_parts.plugins.python_v2.python_plugin import (
        PythonPlugin as PythonPluginV2,
    )

    plugins: dict[str, PluginType] = {
        "go": GoPlugin,
        "maven": MavenPlugin,
        "python": PythonPluginV2,
    }

    if base is None:
        # if the base is missing, assume the latest stable base for now.
        base = "ubuntu@24.04"

    if base in const.PYTHON_V1_BASES:
        plugins["python"] = PythonPluginV1

    return plugins
