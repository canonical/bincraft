#  This file is part of sourcecraft.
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

"""Constants used in sourcecraft."""

from typing import Literal

CommonBaseStr = Literal["ubuntu@22.04", "ubuntu@24.04", "ubuntu@26.04"]
BaseStr = CommonBaseStr
BuildBaseStr = CommonBaseStr | Literal["devel"]

CURRENT_DEVEL_BASE = "ubuntu@26.04"
"""The base that is currently considered to be under development and thus unstable."""

PYTHON_V1_BASES = ("ubuntu@22.04", "ubuntu@24.04")
"""Bases where we use version 1 of the Python plugin."""
