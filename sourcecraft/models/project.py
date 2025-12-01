#  This file is part of sourcecraft.
#
#  Copyright 2023-2025 Canonical Ltd.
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

from collections.abc import Iterable

import craft_application.models
import pydantic
from craft_application.errors import CraftValidationError
from craft_application.models import constraints
from craft_application.models.project import DevelBaseInfo
from craft_providers import bases
from craft_providers.errors import BaseConfigurationError
from typing_extensions import override

from sourcecraft import const


class SourceProject(craft_application.models.Project):
    """Sourcecraft project definition."""

    base: const.BaseStr = pydantic.Field(  # type: ignore[reportGeneralTypeIssues]
        description="The base system image to be used as the run-time environment",
        examples=["ubuntu@22.04", "ubuntu@24.04"],
    )
    """The base system image to be used as the run-time environment.

    If the ``build-base`` key is unset, then the ``base`` key also determines the build
    environment. For example, ``base: ubuntu@24.04`` builds the source in an Ubuntu
    24.04 environment if ``build-base`` is unset.
    """

    build_base: const.BuildBaseStr | None = pydantic.Field(  # type: ignore[reportIncompatibleVariableOverride]
        default=None,
        description="The build environment to use when building the source.",
        examples=["ubuntu@24.04", "devel"],
    )
    """The build environment to use when building the source."""

    license: constraints.LicenseStr | None = None

    summary: constraints.SummaryStr  # type: ignore[reportGeneralTypeIssues]

    description: str  # type: ignore[reportGeneralTypeIssues]
    """The full description of the project.

    This is a free-form field, but it is typically assigned a few brief paragraphs
    detailing what the source is, what it does, what need it meets, and who it is
    useful for.
    """

    contact: constraints.UniqueStrList | None = pydantic.Field(  # type: ignore[reportGeneralTypeIssues]
        default=None,
        description="The author's contact links and email addresses.",
        examples=["[contact@example.com, https://example.com/contact]"],
    )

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

    @classmethod
    @override
    def _get_devel_bases(cls) -> Iterable[DevelBaseInfo]:
        version = const.CURRENT_DEVEL_BASE.split("@")[1]
        return [
            DevelBaseInfo(
                current_devel_base=bases.get_base_alias(("ubuntu", version)),
                devel_base=bases.BuilddBaseAlias.DEVEL,
            )
        ]
