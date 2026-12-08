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
import dataclasses
import pathlib
from typing import TYPE_CHECKING

from craft_parts.plugins.base import Plugin

from bincraft import const

if TYPE_CHECKING:
    from bincraft import models


@dataclasses.dataclass(frozen=True)
class SliceContext:
    """What a plugin may need to know about the bin when generating its slices."""

    project_name: str
    """The name of the bin, which is the ``package`` of the package slices file."""

    prime_dir: pathlib.Path
    """The directory that holds the primed files of every part."""

    prefix: str = const.BIN_SLICE_PREFIX
    """The prefix of a reference to a bin slice, such as ``bin-`` in ``bin-foo_libs``."""


class BincraftPlugin(Plugin):
    """Base class for Bincraft plugins."""

    @classmethod
    @abc.abstractmethod
    def get_slices(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        *,
        is_multi_part: bool,
        context: SliceContext,
    ) -> dict[str, models.Slice]:
        """Generate the slices for a part.

        :param primed_files: The files primed by the part, relative to the prime directory.
        :param part_name: The name of the part.
        :param is_multi_part: Whether more than one part of the project has slices.
        :param context: Information about the bin the part belongs to.
        """
