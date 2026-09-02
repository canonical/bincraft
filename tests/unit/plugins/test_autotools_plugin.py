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

from bincraft.plugins.autotools_plugin import AutotoolsPlugin
from craft_parts import Part, PartInfo, ProjectInfo


def test_get_build_commands(tmp_path):
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )
    part_info.arch_triplet_build_for = (  # pyright: ignore[reportAttributeAccessIssue]  # ty: ignore[unresolved-attribute]
        "my-arch-triplet"
    )

    properties = AutotoolsPlugin.properties_class.unmarshal({"source": "."})
    plugin = AutotoolsPlugin(properties=properties, part_info=part_info)

    configure_line = (
        "./configure --prefix=/usr --bindir=/usr/bin --sbindir=/usr/sbin "
        "--libdir=/usr/lib/my-arch-triplet --libexecdir=/usr/libexec "
        "--includedir=/usr/include --datarootdir=/usr/share --datadir=/usr/share "
        "--sysconfdir=/etc --localstatedir=/var"
    )

    assert configure_line in plugin.get_build_commands()
