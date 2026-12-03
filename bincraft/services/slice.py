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

"""Slice service for generating package slices files."""

from __future__ import annotations

import pathlib
from typing import TYPE_CHECKING, Any, cast

import craft_application.services.base
from craft_cli import errors
from craft_parts.plugins import Plugin

from bincraft import const, models, plugins

if TYPE_CHECKING:
    from bincraft.services.lifecycle import BinLifecycleService

_COPYRIGHT_SLICE = "copyright"
"""The slice that holds the legal files of a package."""


def _merge_slice(
    name: str,
    merged: models.Slice,
    entry_parts: dict[tuple[str, str], str],
    part_slice: models.Slice,
    part_name: str,
) -> None:
    """Add the slice that a part generates to the slice of that name.

    :param name: The name of the slice.
    :param merged: The slice, as the parts before this one made it.
    :param entry_parts: The part that each entry of ``merged`` comes from, by key
        (``essential`` or ``contents``) and entry.
    :param part_slice: The slice that the part generates.
    :param part_name: The name of the part.

    :raises CraftError: if the part and an earlier one give different options to
        the same entry, as the slice would depend on the order of the parts.
    """
    for key in ("essential", "contents"):
        merged_entries: dict[str, Any] = getattr(merged, key)
        entries: dict[str, Any] = getattr(part_slice, key)
        for entry, options in entries.items():
            first_part = entry_parts.setdefault((key, entry), part_name)
            if merged_entries.setdefault(entry, options) != options:
                raise errors.CraftError(
                    f"Parts {first_part!r} and {part_name!r} conflict in the slice "
                    f"{name!r}.",
                    details=(
                        f"{entry!r} in {key!r} is {merged_entries[entry]!r} for "
                        f"{first_part!r} and {options!r} for {part_name!r}."
                    ),
                    resolution=(
                        "Change the parts so that only one of them produces this "
                        "entry, or so that both produce the same one."
                    ),
                )
        if entries:
            # A map that was only changed in place does not count as set, and an
            # unset one is left out of the package slices file.
            setattr(merged, key, merged_entries)


class SliceService(craft_application.services.base.AppService):
    """Service responsible for generating Chisel package slices files."""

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
        context: plugins.SliceContext,
    ) -> dict[str, models.Slice]:
        """Collect slices from all parts with Bincraft plugins.

        Parts that generate a slice of the same name share it: its contents and
        essentials are merged.

        :param bincraft_parts: A mapping of part names to their Bincraft plugin class.
        :param context: Information about the bin, passed on to the plugins.

        :returns: A dict of Chisel slices.

        :raises CraftError: if two parts give different options to the same entry
            of a slice, as the slice would depend on the order of the parts.
        """
        lifecycle_service = cast("BinLifecycleService", self._services.get("lifecycle"))
        slices: dict[str, models.Slice] = {}
        # The part that each entry of a slice comes from, to name it in a conflict.
        entry_parts: dict[str, dict[tuple[str, str], str]] = {}
        is_multi_part = len(bincraft_parts) > 1

        for part_name, plugin_cls in bincraft_parts.items():
            primed_files = lifecycle_service.get_primed_files(part_name)
            part_slices = plugin_cls.get_slices(
                primed_files, part_name, is_multi_part=is_multi_part, context=context
            )
            for name, part_slice in part_slices.items():
                # The first part to generate a slice is merged with itself, which
                # records where its entries come from.
                _merge_slice(
                    name,
                    slices.setdefault(name, part_slice),
                    entry_parts.setdefault(name, {}),
                    part_slice,
                    part_name,
                )

        return slices

    def generate_package_slices_file(self, output_path: pathlib.Path) -> None:
        """Generate a package slices file for the project.

        :param output_path: The filepath to write the package slices file to.
        """
        project = cast(models.SourceProject, self._services.get("project").get())
        plugin_group = self._get_plugins()
        context = plugins.SliceContext(
            project_name=project.name,
            prime_dir=self._services.get("lifecycle").prime_dir,
        )

        bincraft_parts = self._get_bincraft_parts(project.parts, plugin_group)
        slices = self._collect_slices(bincraft_parts, context)

        # A copyright slice is needed by every other slice and comes last.
        essential: dict[str, Any] = {}
        if _COPYRIGHT_SLICE in slices:
            slices[_COPYRIGHT_SLICE] = slices.pop(_COPYRIGHT_SLICE)
            essential[f"{context.prefix}{project.name}_{_COPYRIGHT_SLICE}"] = None

        package_slices_file = models.PackageSlicesFile(
            package=project.name,
            essential=essential,
            slices=slices,
        )
        package_slices_file.to_yaml_file(output_path)
