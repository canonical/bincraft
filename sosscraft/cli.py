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
"""Command-line interface entrypoint."""
import os

from sosscraft import SOSSCraft
from .models import SOSSProject

TRUTHY_STRINGS = ('y', 'yes', 'true', 'on', '1')
FALSEY_STRINGS = ('', 'n', 'no', 'false', 'off', '0')


def _get_environ_bool(var: str) -> bool:
    """Get a boolean value for an environment variable."""
    value = os.getenv(var, '').lower()
    if value not in TRUTHY_STRINGS + FALSEY_STRINGS:
        raise ValueError(f"Unknown value for environment variable {var}: {value}")
    return value in TRUTHY_STRINGS


def main() -> int:
    """Start up and run SOSSCraft."""

    app = SOSSCraft(
        name="sosscraft",
        version="0.0",
        summary="Verify your sources",
        is_managed=_get_environ_bool("SOSSCRAFT_MANAGED_MODE"),
        project_class=SOSSProject,
    )

    return app.run()
