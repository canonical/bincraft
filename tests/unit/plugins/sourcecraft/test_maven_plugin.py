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
"""Unit tests for the maven plugin functionality."""

from typing import cast

import pytest
from bincraft.plugins.sourcecraft.maven_plugin import MavenPlugin, MavenPluginProperties
from craft_parts import Part, PartInfo, ProjectInfo


@pytest.fixture
def part_info(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    cache_dir = tmp_path / "cache"
    cache_dir.mkdir()
    info = PartInfo(
        project_info=ProjectInfo(
            application_name="bincraft",
            cache_dir=cache_dir,
        ),
        part=Part("my-part", {}),
    )
    info.part_build_subdir.mkdir(parents=True, exist_ok=True)
    return info


def _make_plugin(part_info, extra_props=None):
    props = {"source": ".", **(extra_props or {})}
    properties = MavenPlugin.properties_class.unmarshal(props)
    return MavenPlugin(properties=properties, part_info=part_info)


def _props(plugin: MavenPlugin) -> MavenPluginProperties:
    return cast(MavenPluginProperties, plugin._options)


def test_get_build_commands_goal(part_info):
    plugin = _make_plugin(part_info)
    commands = plugin.get_build_commands()

    assert any("deploy" in c for c in commands)


def test_get_build_commands_settings(part_info):
    plugin = _make_plugin(part_info)
    commands = plugin.get_build_commands()
    settings_path = part_info.part_build_subdir / ".parts/.m2/settings.xml"

    assert any(f"mvn -s {settings_path}" in c for c in commands)


def test_reproducible_builds_flag(part_info):
    plugin = _make_plugin(part_info)
    commands = plugin.get_build_commands()

    assert any(
        '-Dproject.build.outputTimestamp="2026-01-01T00:00:00Z"' in c for c in commands
    )


def test_reproducible_builds_flag_property(part_info):
    plugin = _make_plugin(
        part_info, {"maven-source-date-epoch": "2027-01-01T00:00:00Z"}
    )
    commands = plugin.get_build_commands()

    assert any(
        '-Dproject.build.outputTimestamp="2027-01-01T00:00:00Z"' in c for c in commands
    )


def test_mirror_uses_mirrorof_star(part_info):
    _make_plugin(part_info).get_build_commands()
    settings_path = part_info.part_build_subdir / ".parts/.m2/settings.xml"
    assert settings_path.exists()
    content = settings_path.read_text()
    assert "<mirrorOf>*</mirrorOf>" in content


def test_mirror_points_at_usr_share_maven_repo(part_info):
    _make_plugin(part_info).get_build_commands()
    settings_path = part_info.part_build_subdir / ".parts/.m2/settings.xml"
    content = settings_path.read_text()
    mirror_repo_dir = part_info.part_build_subdir / ".parts/mirror/"
    assert str(mirror_repo_dir) in content


def test_no_skip_tests_by_default(part_info):
    plugin = _make_plugin(part_info)
    commands = plugin.get_build_commands()
    assert not any("-Dsurefire.excludes=" in c for c in commands)


def test_skip_tests(part_info):
    plugin = _make_plugin(
        part_info,
        {"maven-skip-tests": ["com.example.SlowTest", "com.example.FlakyTest"]},
    )
    commands = plugin.get_build_commands()
    assert any(
        "-Dsurefire.excludes=com.example.SlowTest,com.example.FlakyTest" in c
        for c in commands
    )


def test_no_modules_restriction_by_default(part_info):
    plugin = _make_plugin(part_info)
    commands = plugin.get_build_commands()
    assert not any("--projects" in c for c in commands)


def test_maven_modules(part_info):
    plugin = _make_plugin(part_info, {"maven-modules": ["module-a", "module-b"]})
    commands = plugin.get_build_commands()
    assert any("--projects module-a,module-b" in c for c in commands)


def test_maven_parameters_passed_to_build(part_info):
    plugin = _make_plugin(part_info, {"maven-parameters": ["-Pfoo", "-DskipITs"]})
    commands = plugin.get_build_commands()
    assert any("-Pfoo" in c and "-DskipITs" in c for c in commands)


def test_compatible_versions_commands_present(part_info):
    plugin = _make_plugin(part_info, {"maven-compatible-versions": ["1.0.0", "1.1.0"]})
    commands = plugin.get_build_commands()
    assert any("1.0.0" in c for c in commands)
    assert any("1.1.0" in c for c in commands)


def test_deploy_goes_to_usr_share_maven_repo(part_info):
    plugin = _make_plugin(part_info)
    commands = plugin.get_build_commands()
    maven_repo_dir = part_info.part_install_dir / "usr/share/maven-repo"
    assert any(str(maven_repo_dir) in c for c in commands)


def test_jars_installed_to_usr_share_java(part_info):
    plugin = _make_plugin(part_info)
    commands = plugin.get_build_commands()
    java_dir = part_info.part_install_dir / "usr/share/java"
    assert any(str(java_dir) in c for c in commands)


def test_no_compatible_version_commands_by_default(part_info):
    plugin = _make_plugin(part_info)
    commands = plugin.get_build_commands()
    # No stub POM loop when no compatible versions requested
    assert not any("stub" in c.lower() and "compat" in c for c in commands)


def test_prepare_repository(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    cache_dir = tmp_path / "cache"
    cache_dir.mkdir()
    info = PartInfo(
        project_info=ProjectInfo(
            application_name="bincraft",
            cache_dir=cache_dir,
        ),
        part=Part("my-part", {"source": ".", "after": ["dep-part"]}),
    )
    info.part_build_subdir.mkdir(parents=True, exist_ok=True)

    plugin = _make_plugin(info)
    commands = plugin.get_build_commands()
    assert any("$CRAFT_STAGE/usr/share/maven-repo" in c for c in commands)
