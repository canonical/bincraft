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
"""The Bincraft meson plugin."""

from __future__ import annotations

import pathlib
import shlex
import sys
from typing import TYPE_CHECKING, Literal, cast

from craft_parts import infos
from craft_parts.plugins import PluginProperties
from typing_extensions import override

from bincraft.plugins.base_plugin import BincraftPlugin

if TYPE_CHECKING:
    from bincraft import models


class MesonPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the meson plugin."""

    plugin: Literal["meson"] = "meson"

    meson_parameters: list[str] = []
    meson_resolve_dependencies: bool = True

    source: str


class MesonPlugin(BincraftPlugin):
    """Build a project that uses the Meson build system."""

    properties_class = MesonPluginProperties

    def __init__(
        self, *, properties: PluginProperties, part_info: infos.PartInfo
    ) -> None:
        super().__init__(properties=properties, part_info=part_info)
        self.default_setup_parameters = [
            "--backend=ninja",
            "--wrap-mode=nofallback",
            "--prefix=/usr",
            "--bindir=bin",
            "--sbindir=sbin",
            f"--libdir=lib/{part_info.arch_triplet_build_for}",
            "--libexecdir=libexec",
            "--includedir=include",
            "--datadir=share",
            "--sysconfdir=/etc",
            "--localstatedir=/var",
        ]

    @override
    def get_build_snaps(self) -> set[str]:
        """Return build-time snap dependencies for this plugin."""
        return set()

    @override
    def get_build_packages(self) -> set[str]:
        """Return build-time apt package dependencies for this plugin."""
        options = cast(MesonPluginProperties, self._options)
        packages = {"meson", "ninja-build", "pkgconf"}
        if options.meson_resolve_dependencies:
            packages.add("apt-file")
        return packages

    @override
    def get_build_environment(self) -> dict[str, str]:
        """Return environment variables required during part build."""
        return {}

    @override
    def get_build_commands(self) -> list[str]:
        """Return shell commands that configure, build and install the part."""
        options = cast(MesonPluginProperties, self._options)
        setup = [
            "meson",
            "setup",
            '"${CRAFT_PART_BUILD}/_meson"',
            '"${CRAFT_PART_SRC_WORK}"',
            *self.default_setup_parameters,
            *(shlex.quote(parameter) for parameter in options.meson_parameters),
        ]
        return [
            *self._dependency_commands(),
            " ".join(setup),
            'meson compile -C "${CRAFT_PART_BUILD}/_meson"',
            'meson install -C "${CRAFT_PART_BUILD}/_meson" --destdir "${CRAFT_PART_INSTALL}"',
        ]

    def _dependency_commands(self) -> list[str]:
        """Return the commands that install what the sources ask for."""
        options = cast(MesonPluginProperties, self._options)
        if not options.meson_resolve_dependencies:
            return []

        triplet = self._part_info.arch_triplet_build_for
        resolve = (
            f'packages=$("{sys.executable}" -m bincraft.plugins.meson_deps '
            f'"${{CRAFT_PART_SRC_WORK}}" --arch-triplet {triplet})'
        )
        return [
            "apt-file update",
            resolve,
            (
                '[ -z "${packages}" ] || '
                "apt-get install --yes --no-install-recommends ${packages}"
            ),
        ]

    @override
    @classmethod
    def get_slices(
        cls, primed_files: set[pathlib.Path], part_name: str, *, is_multi_part: bool
    ) -> dict[str, models.Slice]:
        return {}
