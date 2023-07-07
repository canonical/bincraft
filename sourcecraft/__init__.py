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
"""Sourcecraft: Verify your sources."""

from craft_parts.features import Features

from . import models
from .application import Sourcecraft
from .services import SourcePackageService

try:
    # This only gets created at wheel-creation time, so we're ignoring all of
    # it for type checking purposes.
    from ._version import (  # type: ignore[import]
        __version__,  # pyright: ignore[reportUnknownVariableType]
    )
except ImportError:  # pragma: no cover
    from importlib.metadata import version, PackageNotFoundError

    try:
        __version__ = version("sourcecraft")
    except PackageNotFoundError:
        __version__ = "dev"

Features(enable_overlay=False)

__all__ = ["__version__", "models", "Sourcecraft", "SourcePackageService"]
