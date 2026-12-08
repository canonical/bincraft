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
"""Bincraft Flutter plugin."""

from __future__ import annotations

import pathlib
from typing import TYPE_CHECKING, Literal

from craft_parts.plugins.properties import PluginProperties
from typing_extensions import override

from bincraft.plugins.base_plugin import BincraftPlugin, SliceContext

if TYPE_CHECKING:
    from bincraft import models


class FlutterPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the Flutter plugin."""

    plugin: Literal["flutter"] = "flutter"


class FlutterPlugin(BincraftPlugin):
    """Build a Flutter project and install the Linux bundle output."""

    properties_class = FlutterPluginProperties
    supports_strict_mode = True

    @override
    def get_build_snaps(self) -> set[str]:
        """Return build-time snap dependencies for this plugin."""
        return set()

    @override
    def get_build_packages(self) -> set[str]:
        """Return build-time apt package dependencies for this plugin."""
        return set()

    @override
    def get_build_environment(self) -> dict[str, str]:
        """Return environment variables required during part build."""
        return {}

    @override
    def get_build_commands(self) -> list[str]:
        """Return shell commands that build and stage the Flutter Linux artifact."""
        return [
            'target="${CRAFT_PART_INSTALL}/usr/lib/${CRAFT_ARCH_TRIPLET_BUILD_FOR}/${CRAFT_PART_NAME}"',
            "flutter build linux --release",
            'mkdir --parents "${target}"',
            'cp --archive build/linux/*/release/bundle/. "${target}"',
            'mkdir --parents "${CRAFT_PART_INSTALL}/usr/bin"',
            'ln --symbolic "../lib/${CRAFT_ARCH_TRIPLET_BUILD_FOR}/${CRAFT_PART_NAME}/${CRAFT_PART_NAME}" "${CRAFT_PART_INSTALL}/usr/bin/${CRAFT_PART_NAME}"',
        ]

    @override
    @classmethod
    def get_slices(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        *,
        is_multi_part: bool,
        context: SliceContext,
    ) -> dict[str, models.Slice]:
        return {}
