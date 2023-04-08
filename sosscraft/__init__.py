#  This file is part of sosscraft.
#
#  Copyright 2023 Canonical Ltd.
#
#  This program is free software: you can redistribute it and/or modify it
#  under the terms of the GNU Lesser General Public License version 3, as
#  published by the Free Software Foundation.
#
#  This program is distributed in the hope that it will be useful, but WITHOUT
#  ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
#  SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
#  See the GNU General Public License for more details.
#
#  You should have received a copy of the GNU General Public License along
#  with this program.  If not, see <http://www.gnu.org/licenses/>.
"""SOSSCraft: Verify your sources."""

from pkg_resources import get_distribution, DistributionNotFound

from craft_parts.features import Features

from .app import SOSSCraft
from .parts import SOSSPartsLifecycle
from . import models

try:
    __version__ = get_distribution(__name__).version
except DistributionNotFound:
    __version__ = "dev"

Features(enable_overlay=False)

__all__ = [
    "__version__",
    "models",
    "SOSSCraft",
    "SOSSPartsLifecycle"
]
