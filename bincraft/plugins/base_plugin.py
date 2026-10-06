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
"""Base plugin class for Bincraft."""

from __future__ import annotations

import abc
import pathlib
from typing import TYPE_CHECKING

from craft_parts.plugins.base import Plugin

if TYPE_CHECKING:
    from bincraft import models


class BincraftPlugin(Plugin):
    """Base class for Bincraft plugins."""

    @classmethod
    @abc.abstractmethod
    def get_slices(
        cls, primed_files: set[pathlib.Path], part_name: str, *, is_multi_part: bool
    ) -> dict[str, models.Slice]:
        """Generate slice definitions for a part."""
