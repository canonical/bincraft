#  This file is part of sourcecraft.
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
from craft_providers.lxd import LXDProvider, configure_buildd_image_remote
from craft_providers.multipass import MultipassProvider

from sourcecraft.app import SourceCraft

from .models import SourceProject
from .provider import SourceProviderManager


def _get_lxd() -> LXDProvider:
    configure_buildd_image_remote()
    return LXDProvider(lxd_project="sourcecraft")


def main() -> int:
    """Start up and run Sourcecraft."""
    provider_manager = SourceProviderManager(
        "sourcecraft",
        provider_map={
            "lxd": _get_lxd,
            "multipass": MultipassProvider,
        },
    )

    app = SourceCraft(
        name="sourcecraft",
        version="0.0",
        summary="Verify your sources",
        manager=provider_manager,
        project_class=SourceProject,
    )

    return app.run()
