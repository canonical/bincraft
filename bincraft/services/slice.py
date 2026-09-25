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

"""Slice service for generating package slice definitions."""

from __future__ import annotations

import pathlib
from typing import TYPE_CHECKING, Any, cast

import craft_application.services.base
from craft_parts.plugins import Plugin

from bincraft import const, models, plugins

if TYPE_CHECKING:
    from bincraft.services.lifecycle import BinLifecycleService


class SliceService(craft_application.services.base.AppService):
    """Service responsible for generating Chisel package slice definitions."""

    def _get_plugins(self) -> dict[str, type[Plugin]]:
        """Get the plugins registered for the current build."""
        build_plan = self._services.get("build_plan").plan()[0]

        return (
            plugins.get_plugin_group(
                str(build_plan.build_base), mode=const.ProjectType.BINCRAFT
            )
            or {}
        )

    def _get_bincraft_parts(
        self, parts: dict[str, Any], plugin_group: dict[str, type[Plugin]]
    ) -> dict[str, type[plugins.BincraftPlugin]]:
        """Return a mapping of part names to their plugin class for primed Bincraft parts.

        :param parts: The parts used in the project.
        :param plugin_group: The registered plugins.

        :returns: A mapping of part names to their Bincraft plugin class.
        """
        lifecycle_service = cast("BinLifecycleService", self._services.get("lifecycle"))
        bincraft_parts: dict[str, type[plugins.BincraftPlugin]] = {}

        for part_name, part_data in parts.items():
            plugin_name = part_data.get("plugin")
            plugin_cls = plugin_group.get(plugin_name)

            if (
                plugin_cls
                and issubclass(plugin_cls, plugins.BincraftPlugin)
                and lifecycle_service.get_primed_files(part_name)
            ):
                bincraft_parts[part_name] = plugin_cls

        return bincraft_parts

    def _collect_slices(
        self,
        bincraft_parts: dict[str, type[plugins.BincraftPlugin]],
    ) -> dict[str, models.Slice]:
        """Collect slice definitions from all parts with Bincraft plugins.

        :param bincraft_parts: A mapping of part names to their Bincraft plugin class.

        :returns: A dict of Chisel slices.
        """
        lifecycle_service = cast("BinLifecycleService", self._services.get("lifecycle"))
        slices: dict[str, models.Slice] = {}
        is_multi_part = len(bincraft_parts) > 1

        for part_name, plugin_cls in bincraft_parts.items():
            primed_files = lifecycle_service.get_primed_files(part_name)
            part_slices = plugin_cls.get_slices(
                primed_files, part_name, is_multi_part=is_multi_part
            )
            slices.update(part_slices)

        return slices

    def generate_psd(self, output_path: pathlib.Path) -> None:
        """Generate a package slice definition file for the project.

        :param output_path: The filepath to write the package slice definition to.
        """
        project = cast(models.SourceProject, self._services.get("project").get())
        plugin_group = self._get_plugins()

        bincraft_parts = self._get_bincraft_parts(project.parts, plugin_group)
        slices = self._collect_slices(bincraft_parts)
        slices["copyright"] = models.Slice(
            contents={f"/usr/share/doc/{project.name}/copyright": None}
        )

        psd = models.PackageSliceDefinition(
            package=project.name,
            essential=[f"{project.name}_copyright"],
            slices=slices,
        )
        psd.to_yaml_file(output_path)
