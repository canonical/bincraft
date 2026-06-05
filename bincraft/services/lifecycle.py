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
"""Lifecycle service for bincraft."""

from __future__ import annotations

import craft_platforms
from craft_application import services
from craft_parts.plugins import Plugin
from typing_extensions import override

from bincraft import plugins
from bincraft.const import ProjectType


class BaseLifecycleService(services.LifecycleService):
    """Lifecycle service subclass for Bincraft."""

    @override
    def setup(self) -> None:
        """Initialize the LifecycleManager with previously-set arguments."""
        # Configure extra args to the LifecycleManager
        project = self._services.get("project").get()
        base = project.effective_base
        usrmerged_by_default = True

        # Bases older than 26.04 do not get usermerged install dirs by default
        if base in ("ubuntu@22.04", "ubuntu@24.04"):
            usrmerged_by_default = False

        self._manager_kwargs.update(
            usrmerged_by_default=usrmerged_by_default,
        )

        super().setup()


class SourceLifecycleService(BaseLifecycleService):
    """Lifecycle service for Bincraft operating in "sourcecraft" mode."""

    @override
    @staticmethod
    def get_plugin_group(
        build_info: craft_platforms.BuildInfo,
    ) -> dict[str, type[Plugin]] | None:
        """Get the plugin group for a given base."""
        return plugins.get_plugin_group(
            str(build_info.build_base), mode=ProjectType.SOURCECRAFT
        )


class BinLifecycleService(BaseLifecycleService):
    """Lifecycle service for Bincraft operating in "bincraft" mode."""

    @override
    @staticmethod
    def get_plugin_group(
        build_info: craft_platforms.BuildInfo,
    ) -> dict[str, type[Plugin]] | None:
        """Get the plugin group for a given base."""
        return plugins.get_plugin_group(
            str(build_info.build_base), mode=ProjectType.BINCRAFT
        )
