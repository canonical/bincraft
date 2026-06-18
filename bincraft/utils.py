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

"""Utilities for bincraft."""

from __future__ import annotations

import sys
from typing import Any

from typing_extensions import override

if sys.version_info >= (3, 11):
    from enum import StrEnum
else:
    import enum

    class StrEnum(str, enum.Enum):
        """String-like enum class for easy string-enum interop."""

        @staticmethod
        @override
        def _generate_next_value_(
            name: str, start: Any, count: int, last_values: list[str]
        ) -> str:
            return name

        def __str__(self) -> str:
            return str(self.value)
