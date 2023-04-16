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
from craft_providers.lxd import configure_buildd_image_remote, LXDProvider
from craft_providers.multipass import MultipassProvider

from . import SOSSCraft
from .models import SOSSProject
from .provider import SOSSProviderManager


def get_lxd():
    configure_buildd_image_remote()
    return LXDProvider(lxd_project="sosscraft")


def main() -> int:
    """Start up and run SOSSCraft."""

    provider_manager = SOSSProviderManager(
        "sosscraft",
        provider_map={
            "lxd": get_lxd,
            "multipass": MultipassProvider,
        },
    )

    app = SOSSCraft(
        name="sosscraft",
        version="0.0",
        summary="Verify your sources",
        manager=provider_manager,
        project_class=SOSSProject,
    )

    return app.run()
