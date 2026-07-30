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

import pytest
from bincraft.plugins.js_plugin import JsPlugin
from craft_parts import Part, PartInfo, ProjectInfo


@pytest.fixture
def plugin(tmp_path):
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )
    properties = JsPlugin.properties_class.unmarshal({"source": "."})
    return JsPlugin(properties=properties, part_info=part_info)


def test_get_build_commands(plugin):
    commands = plugin.get_build_commands()

    assert "TARBALL=$(npm pack --silent | tail -1)" in commands
    assert 'DEST="${CRAFT_PART_INSTALL}/usr/share/nodejs/${PKG_NAME}"' in commands
    # exec bits must be stripped so nothing under /usr/share is executable
    assert 'find "${DEST}" -type f -exec chmod a-x {} +' in commands


def test_bin_wrappers(plugin):
    wrappers = plugin.get_build_commands()[-1]

    # the target must be the process entry point, not require()d from a shim
    assert 'exec node "/usr/share/nodejs/%s/%s" "$@"' in wrappers
    # bin entries escaping the package directory must fail the build
    assert "invalid bin entry" in wrappers
    assert "path.isAbsolute" in wrappers


def test_build_environment_blocks_registry(plugin):
    env = plugin.get_build_environment()

    assert env["npm_config_registry"] == "https://localhost:1"
    assert env["NODE_ENV"] == "production"


def test_no_hardcoded_tooling(plugin):
    assert plugin.get_build_snaps() == set()
    assert plugin.get_build_packages() == set()
