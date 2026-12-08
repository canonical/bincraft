#  This file is part of bincraft.
#
#  Copyright 2024 Canonical Ltd.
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

"""Constants used in bincraft."""

import pathlib
from enum import Enum
from typing import Literal

CommonBaseStr = Literal["ubuntu@22.04", "ubuntu@24.04", "ubuntu@26.04"]
BaseStr = CommonBaseStr
BuildBaseStr = CommonBaseStr | Literal["devel"]

CURRENT_DEVEL_BASE = None
"""The base that is currently considered to be under development and thus unstable."""

PYTHON_V1_BASES = ("ubuntu@22.04", "ubuntu@24.04")
"""Bases where we use version 1 of the Python plugin."""

BIN_SLICE_PREFIX = "bin-"
"""The prefix that a release puts in front of a bin's name in slice references.

The release owns this value (``default-prefix`` of the ``bin`` store in
``chisel.yaml``). Bincraft cannot read it, so it assumes the value used by
chisel-releases.
"""


class ProjectType(Enum):
    """The type of project for a given run.

    Should be either 'bincraft' (the default in most cases), or 'sourcecraft' (the
    legacy behavior enabled by the presence of a sourcecraft.yaml project file).
    """

    BINCRAFT = 1
    SOURCECRAFT = 2

    @staticmethod
    def from_path(path: pathlib.Path) -> "ProjectType":
        """Determine the application's 'mode' based on the project file.

        The 'mode' defines the application's overall behavior. "Bincraft" mode is the default
        and means the bin-centric approach to plugins. "Sourcecraft" mode is the "legacy"
        behavior with dependencies represented via separate parts.

        This follows these rules:
        - If there is a 'bincraft.yaml' file, the mode is Bincraft
        - Otherwise, if there is a 'sourcecraft.yaml' file, the mode is Sourcecraft
        - Otherwise, the mode is Bincraft (the default mode).
        """
        bincraft = path / "bincraft.yaml"
        sourcecraft = path / "sourcecraft.yaml"

        if bincraft.is_file():
            return ProjectType.BINCRAFT
        if sourcecraft.is_file():
            return ProjectType.SOURCECRAFT

        # If no project file exists, default to bincraft
        return ProjectType.BINCRAFT
