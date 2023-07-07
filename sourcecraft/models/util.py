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
"""Various utility models for sourcecraft models."""
from typing import Literal

import license_expression  # type: ignore[import]
from craft_application.errors import CraftValidationError
from craft_application.models import CraftBaseModel
from pydantic import ConstrainedStr


class SourceBase(CraftBaseModel):
    """Source base file configuration."""

    name: Literal["ubuntu"]
    channel: Literal["22.04", "23.04", "devel"]


class LicenseStr(ConstrainedStr):
    """A license string for a source base."""

    @classmethod
    def validate(cls, value: str) -> str:
        """Ensure the provided licence is a valid SPDX licence."""
        licensing = license_expression.get_spdx_licensing()
        try:
            lic = licensing.parse(  # pyright: ignore[reportUnknownMemberType]
                value, validate=True
            )
            if lic is None:
                raise ValueError()
        except (license_expression.ExpressionError, ValueError):
            raise CraftValidationError(
                f"Invalid license: {value!r}",
                details="License value must be a valid SPDX license identifier.",
                resolution="Use a valid SPDX license string.",
                docs_url="https://spdx.org/licenses/",
            ) from None
        return str(lic.simplify())
