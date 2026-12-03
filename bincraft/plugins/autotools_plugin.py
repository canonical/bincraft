# -*- Mode:Python; indent-tabs-mode:nil; tab-width:4 -*-
#
# Copyright 2026 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU General Public License version 3 as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License
# along with this program.  If not, see <http://www.gnu.org/licenses/>.

"""The Bincraft autotools plugin."""

from __future__ import annotations

import pathlib
from typing import TYPE_CHECKING

from craft_parts import infos
from craft_parts.plugins import PluginProperties, autotools_plugin
from typing_extensions import override

from bincraft.plugins.base_plugin import BincraftPlugin, SliceContext

if TYPE_CHECKING:
    from bincraft import models


class AutotoolsPlugin(BincraftPlugin, autotools_plugin.AutotoolsPlugin):
    """Autotools plugin for bincraft."""

    def __init__(
        self, *, properties: PluginProperties, part_info: infos.PartInfo
    ) -> None:
        super().__init__(properties=properties, part_info=part_info)
        self.default_configure_parameters = [
            "--prefix=/usr",
            "--bindir=/usr/bin",
            "--sbindir=/usr/sbin",
            f"--libdir=/usr/lib/{part_info.arch_triplet_build_for}",
            "--libexecdir=/usr/libexec",
            "--includedir=/usr/include",
            "--datarootdir=/usr/share",
            "--datadir=/usr/share",
            "--sysconfdir=/etc",
            "--localstatedir=/var",
        ]

    @override
    @classmethod
    def get_slices(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        *,
        is_multi_part: bool,
        context: SliceContext,
    ) -> dict[str, models.Slice]:
        return {}
