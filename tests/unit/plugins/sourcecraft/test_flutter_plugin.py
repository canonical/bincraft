#  This file is part of bincraft.
#
#  Copyright 2026 Canonical Ltd.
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
"""Tests for the Flutter plugin."""

from bincraft.plugins.sourcecraft.flutter_plugin import FlutterPlugin
from craft_parts import Part, PartInfo, ProjectInfo


def test_flutter_plugin_build_commands(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)

    cache_dir = tmp_path / "cache"
    cache_dir.mkdir()
    properties = FlutterPlugin.properties_class.unmarshal(
        {
            "plugin": "flutter",
            "source": ".",
        }
    )
    part_info = PartInfo(
        project_info=ProjectInfo(
            application_name="testcraft",
            cache_dir=cache_dir,
        ),
        part=Part(
            "my-part",
            {
                "plugin": "flutter",
                "source": ".",
            },
            plugin_properties=properties,
        ),
    )
    plugin = FlutterPlugin(properties=properties, part_info=part_info)

    assert plugin.get_build_snaps() == {"flutter"}

    commands = plugin.get_build_commands()

    assert commands == [
        'target="${CRAFT_PART_INSTALL}/usr/lib/${CRAFT_ARCH_TRIPLET_BUILD_FOR}/${CRAFT_PART_NAME}"',
        "flutter build linux --release",
        'mkdir --parents "${target}"',
        'cp --archive build/linux/*/release/bundle/. "${target}"',
        'mkdir --parents "${CRAFT_PART_INSTALL}/usr/bin"',
        "ln --symbolic ../lib/${CRAFT_ARCH_TRIPLET_BUILD_FOR}/${CRAFT_PART_NAME}/${CRAFT_PART_NAME} ${CRAFT_PART_INSTALL}/usr/bin/${CRAFT_PART_NAME}",
    ]
