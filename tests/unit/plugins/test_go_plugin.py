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
"""Unit tests for the Bincraft Go plugin."""

import pytest
from craft_parts import Part, PartInfo, ProjectInfo

from bincraft.plugins.go_plugin import GoPlugin


@pytest.fixture()
def plugin(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    cache_dir = tmp_path / "cache"
    cache_dir.mkdir()
    part_info = PartInfo(
        project_info=ProjectInfo(
            application_name="testcraft",
            cache_dir=cache_dir,
        ),
        part=Part("my-part", {}),
    )
    properties = GoPlugin.properties_class.unmarshal({"source": "."})
    return GoPlugin(properties=properties, part_info=part_info)


def test_get_build_commands_includes_go_install(plugin):
    """Compiled output step (go install) must be present."""
    commands = plugin.get_build_commands()
    assert any("go install" in cmd for cmd in commands)


def test_get_build_commands_includes_gobin(plugin):
    """GOBIN environment variable should point inside the install dir."""
    env = plugin.get_build_environment()
    install_dir = plugin._part_info.part_install_dir
    assert env.get("GOBIN") == f"{install_dir}/bin"


def test_get_build_commands_resolves_module_path(plugin):
    """A step that resolves the module import path from go.mod must be present."""
    commands = plugin.get_build_commands()
    assert "MODULE_PATH=$(go list -m)" in commands


def test_get_build_commands_creates_gocode_dir(plugin):
    """A mkdir command for the Debian-standard gocode source path must be present."""
    commands = plugin.get_build_commands()
    install_dir = plugin._part_info.part_install_dir
    assert (
        f'mkdir -p "{install_dir}/usr/share/gocode/src/$MODULE_PATH"' in commands
    )


def test_get_build_commands_copies_source_tree(plugin):
    """A cp command that installs the source into the gocode tree must be present."""
    commands = plugin.get_build_commands()
    install_dir = plugin._part_info.part_install_dir
    assert any(
        "cp --archive --link --no-dereference" in cmd
        and f'"{install_dir}/usr/share/gocode/src/$MODULE_PATH"' in cmd
        for cmd in commands
    )


def test_get_build_commands_source_after_compile(plugin):
    """Source-copy commands must appear after the go install command."""
    commands = plugin.get_build_commands()
    go_install_idx = next(
        i for i, cmd in enumerate(commands) if "go install" in cmd
    )
    module_path_idx = commands.index("MODULE_PATH=$(go list -m)")
    assert module_path_idx > go_install_idx
