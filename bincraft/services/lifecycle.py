#  This file is part of bincraft.
#
#  Copyright 2025-2026 Canonical Ltd.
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

import pathlib
import subprocess
from collections.abc import Generator
from typing import cast

import craft_platforms
from craft_application import services
from craft_cli import errors
from craft_parts.parts import part_by_name
from craft_parts.plugins import Plugin
from craft_parts.state_manager import states
from craft_parts.state_manager.prime_state import PrimeState
from craft_parts.steps import Step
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
            build_environment=list(_get_dpkg_buildflags()),
            # Exported to the parts as CRAFT_PROJECT_NAME. Plugins that install
            # into a directory named after the bin, such as /usr/share/doc/<bin>,
            # read it from there.
            project_name=project.name,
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

    def get_primed_files(self, part_name: str) -> set[pathlib.Path]:
        """Get the set of primed files for a given part as relative paths.

        This should be moved to craft-parts, alongside get_primed_staged_packages().
        """
        part = part_by_name(part_name, self._lcm._part_list)  # noqa: SLF001
        state = cast(PrimeState, states.load_step_state(part, Step.PRIME))
        if not state:
            return set()

        return state.files


def _get_dpkg_buildflags() -> Generator[str]:
    try:
        res = subprocess.run(
            ["dpkg-buildflags", "--export=sh"],
            capture_output=True,
            text=True,
            check=True,
        )
    except subprocess.CalledProcessError as err:
        raise errors.CraftError(f"error obtaining build flags: {err.stderr}")
    except FileNotFoundError:
        raise errors.CraftError(
            "required tool 'dpkg-buildflags' not found on PATH; install the 'dpkg-dev' package"
        )

    for line in res.stdout.splitlines():
        yield line.removeprefix("export ")
