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

import craft_application.models
import pydantic
from craft_application.errors import CraftValidationError
from craft_application.models import constraints
from craft_providers import bases
from craft_providers.errors import BaseConfigurationError

from sourcecraft import const


class BuildPlanner(craft_application.models.BuildPlanner):
    """The BuildPlanner obtains a build plan for the project."""

    # can be removed after https://github.com/canonical/craft-application/issues/348
    @property
    def effective_base(self) -> bases.BaseName:
        """Get the Base name for craft-providers."""
        if self.build_base == "devel":
            return bases.BaseName("ubuntu", self.build_base)

        return super().effective_base


class SourceProject(craft_application.models.Project):
    """Sourcecraft project definition."""

    base: const.BaseStr  # type: ignore[reportGeneralTypeIssues]
    build_base: const.BuildBaseStr | None = None  # type: ignore[reportIncompatibleVariableOverride]
    license: constraints.LicenseStr | None = None

    summary: constraints.SummaryStr  # type: ignore[reportGeneralTypeIssues]
    description: str  # type: ignore[reportGeneralTypeIssues]
    contact: constraints.UniqueStrList | None = None  # type: ignore[reportGeneralTypeIssues]

    # can be removed after https://github.com/canonical/craft-application/issues/348
    @classmethod
    def _providers_base(cls, base: str) -> bases.BaseAlias | None:
        """Get a BaseAlias from the Project base.

        :param base: The base name.

        :returns: The BaseAlias for the base or None if the base does not map to
          a BaseAlias.

        :raises CraftValidationError: If the project's base cannot be determined.
        """
        if base == "devel":
            return bases.get_base_alias(("ubuntu", base))

        return super()._providers_base(base)

    @pydantic.field_validator("contact", mode="before")
    @classmethod
    def _vectorise_contact(
        cls, field_value: str | constraints.UniqueStrList | None
    ) -> constraints.UniqueStrList | None:
        if isinstance(field_value, str):
            field_value = [field_value]
        return field_value

    # can be removed after https://github.com/canonical/craft-application/issues/348
    @property
    def effective_base(self) -> bases.BaseName:
        """Base name for craft-providers."""
        base = self.build_base if self.build_base else self.base

        try:
            if base == "devel":
                name, channel = "ubuntu", str(self.base)
            else:
                name, channel = base.split("@")
            return bases.BaseName(name, channel)
        except (ValueError, BaseConfigurationError) as err:
            raise CraftValidationError(f"Unknown base {base!r}") from err
