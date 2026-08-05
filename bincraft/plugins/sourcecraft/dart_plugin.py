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
"""Bincraft Dart plugins."""

from __future__ import annotations

from typing import Literal

from craft_parts.plugins.base import Plugin
from craft_parts.plugins.properties import PluginProperties
from overrides import override  # type: ignore[reportUnknownVariableType]


class DartPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the Dart plugin."""

    plugin: Literal["dart"] = "dart"


class DartPlugin(Plugin):
    """Build a Dart project by staging its resolved source tree."""

    properties_class = DartPluginProperties
    supports_strict_mode = True

    @override
    def get_build_snaps(self) -> set[str]:
        """Return build-time snap dependencies for this plugin."""
        return set()

    @override
    def get_build_packages(self) -> set[str]:
        """Return build-time apt package dependencies for this plugin."""
        return {"jq"}

    @override
    def get_build_environment(self) -> dict[str, str]:
        """Return environment variables required during part build."""
        return {}

    @override
    def get_build_commands(self) -> list[str]:
        """Return shell commands that stage the resolved Dart source tree."""
        return [
            'deps_json=$( dart pub -C "${CRAFT_PART_SRC_WORK}" deps --json )',
            'package=$( echo "${deps_json}" | jq --raw-output ".root" )',
            'version=$( echo "${deps_json}" | jq --raw-output --arg ROOT "${package}" \'.packages[] | select(.name==$ROOT) | .version\' )',
            'target="${CRAFT_PART_INSTALL}/usr/share/src/pub/hosted/pub.dev/${package}-${version}"',
            'mkdir --parents "${target}"',
            'cp --archive "${CRAFT_PART_SRC_WORK}"/. "${target}"',
        ]
