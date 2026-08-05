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
"""Tests for the Dart plugin."""

from bincraft.plugins.sourcecraft.dart_plugin import DartPlugin
from craft_parts import Part, PartInfo, ProjectInfo


def test_dart_plugin_build_commands(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)

    cache_dir = tmp_path / "cache"
    cache_dir.mkdir()
    properties = DartPlugin.properties_class.unmarshal(
        {
            "plugin": "dart",
            "source": ".",
        }
    )
    part_info = PartInfo(
        project_info=ProjectInfo(
            application_name="testcraft",
            cache_dir=cache_dir,
        ),
        part=Part(
            "my-part", {"plugin": "dart", "source": "."}, plugin_properties=properties
        ),
    )
    plugin = DartPlugin(properties=properties, part_info=part_info)

    commands = plugin.get_build_commands()

    assert commands == [
        'deps_json=$( dart pub -C "${CRAFT_PART_SRC_WORK}" deps --json )',
        'package=$( echo "${deps_json}" | jq --raw-output ".root" )',
        'version=$( echo "${deps_json}" | jq --raw-output --arg ROOT "${package}" \'.packages[] | select(.name==$ROOT) | .version\' )',
        'target="${CRAFT_PART_INSTALL}/usr/share/src/pub/hosted/pub.dev/${package}-${version}"',
        'mkdir --parents "${target}"',
        'cp --archive "${CRAFT_PART_SRC_WORK}"/. "${target}"',
    ]
