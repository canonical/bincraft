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

    @classmethod
    def get_slices_from_build(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        *,
        is_multi_part: bool,
        build_dir: pathlib.Path,
    ) -> dict[str, models.Slice]:
        """Generate slice definitions for a part, given its build directory.

        Plugins that know more about what they installed than the primed files
        tell, such as from the build system's own install plan, can override
        this. It defaults to :meth:`get_slices`.
        """
        del build_dir
        return cls.get_slices(primed_files, part_name, is_multi_part=is_multi_part)
