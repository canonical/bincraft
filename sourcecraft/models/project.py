#  This file is part of sourcecraft.
#
#  Copyright 2023 Canonical Ltd.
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

from typing import Any, Optional

import pydantic
from craft_application.errors import CraftValidationError
from craft_application.models import BuildInfo, Project, ProjectName
from craft_application.util import get_host_architecture
from craft_providers import bases

from sourcecraft.models.util import LicenseStr, SourceBase


class SourceProject(Project):
    """Sourcecraft project definition."""

    base: SourceBase
    license: LicenseStr
    source_part: Optional[ProjectName]

    @pydantic.validator("source_part")
    def validate_source_part(
        cls, value: Optional[str], values: dict[str, Any]
    ) -> Optional[str]:
        """Validate the source part."""
        if value is None and values["name"] not in values["parts"]:
            raise CraftValidationError(f"Source part not found: {values['name']!r}")
        if isinstance(value, str) and value not in values["parts"]:
            raise CraftValidationError(f"Source part not found: {value!r}")
        return value

    def get_build_plan(self) -> list[BuildInfo]:
        """Obtain the list of architectures and bases from the project file."""
        base = self.effective_base

        # We still do not support platforms on sourcecraft
        build_on = get_host_architecture()
        return [
            BuildInfo(
                platform=build_on, build_on=build_on, build_for=build_on, base=base
            )
        ]

    @property
    def effective_base(self) -> bases.BaseName:
        """Base name for craft-providers."""
        return bases.BaseName(self.base.name, self.base.channel)
