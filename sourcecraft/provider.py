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
"""craft_providers manager."""
from typing import Dict, Tuple, Type, cast

import craft_providers
from craft_application import ProviderManager
from craft_providers.bases import BuilddBase, BuilddBaseAlias
from craft_providers.bases.buildd import Snap

source_bases: Dict[str, Tuple[BuilddBaseAlias, Type[craft_providers.Base]]] = {
    "core22": (BuilddBaseAlias.JAMMY, BuilddBase),
    "22.04": (BuilddBaseAlias.JAMMY, BuilddBase),
    "ubuntu_devel": (BuilddBaseAlias.DEVEL, BuilddBase),
}


class SourceProviderManager(ProviderManager):
    """craft-providers ProviderManager for Sourcecraft."""

    def get_configuration(
        self,
        *,
        base: str,
        instance_name: str,
    ) -> craft_providers.Base:
        """Get the base configuration from a base name.

        :param base: The base to lookup.
        :param instance_name: A name to assign to the instance.
        """
        alias, base_class = source_bases[base]
        base_class = cast(Type[BuilddBase], base_class)
        return base_class(
            alias=alias,
            hostname=instance_name,
            snaps=[Snap(name="sourcecraft", channel=None, classic=True)],
            environment={self.managed_mode_env: "1"},
        )
