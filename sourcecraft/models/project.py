#  This file is part of sourcecraft.
#
#  Copyright 2023-2024 Canonical Ltd.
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
"""Sourcecraft project definition.

This module defines a sourcecraft.yaml file, exportable to a JSON schema.
"""
from __future__ import annotations

from typing import cast

from craft_application.models import BuildInfo, BuildPlanner, Project
from craft_application.util import get_host_architecture
from craft_providers import bases
from typing_extensions import override

from sourcecraft.models.util import LicenseStr, SourceBase


class SourcecraftBuildPlanner(BuildPlanner):
    """A project model that creates build plans."""

    base: SourceBase

    def get_build_plan(self) -> list[BuildInfo]:
        """Get the build plan for this project."""
        base = bases.BaseName(self.base.name, self.base.channel)

        # We still do not support platforms on sourcecraft
        build_on = get_host_architecture()

        return [
            BuildInfo(
                platform=build_on,
                build_on=build_on,
                build_for=build_on,
                base=base,
            )
        ]


class SourceProject(Project):
    """Sourcecraft project definition."""

    base: SourceBase  # type: ignore[reportGeneralTypeIssues]
    license: LicenseStr  # type: ignore[reportIncompatibleVariableOverride]

    @property
    def effective_base(self) -> bases.BaseName:
        """Base name for craft-providers."""
        return bases.BaseName(self.base.name, self.base.channel)

    @classmethod
    @override
    def _providers_base(cls, base: str) -> bases.BaseAlias | None:
        # We need to cast here because the superclass assumes base is a string
        source_base = cast(SourceBase, base)
        return bases.get_base_alias((source_base.name, source_base.channel))
