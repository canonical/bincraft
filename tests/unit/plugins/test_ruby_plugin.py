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

import subprocess

import pydantic
import pytest
from bincraft.plugins.ruby_plugin import (
    GEM_PREFIX,
    RubyPlugin,
    RubyPluginEnvironmentValidator,
)
from craft_parts import Part, PartInfo, ProjectInfo, errors


@pytest.fixture
def part_info(tmp_path):
    return PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )


@pytest.fixture
def plugin(part_info):
    properties = RubyPlugin.properties_class.unmarshal({"source": "."})
    return RubyPlugin(properties=properties, part_info=part_info)


def test_no_hardcoded_tooling(plugin):
    assert plugin.get_build_snaps() == set()
    assert plugin.get_build_packages() == set()


def test_properties_reject_unknown_keys():
    with pytest.raises(pydantic.ValidationError):
        RubyPlugin.properties_class.unmarshal({"source": ".", "ruby-gems": ["rake"]})


def test_build_environment(plugin):
    env = plugin.get_build_environment()

    # gems install into the part, dependencies resolve from the stage area
    # and the distribution's own gem directories
    assert env["GEM_HOME"] == "${CRAFT_PART_INSTALL}" + GEM_PREFIX
    assert env["GEM_PATH"].startswith("${CRAFT_STAGE}" + GEM_PREFIX + ":")
    assert "Gem.default_path" in env["GEM_PATH"]


def test_build_commands(plugin):
    commands = plugin.get_build_commands()
    script = "\n".join(commands)

    # exactly one gemspec is packaged
    assert "set -- *.gemspec" in commands[0]
    assert 'gem build "${GEMSPEC}" --output "${GEM_FILE}"' in commands
    # offline install; --install-dir is never used as it would make RubyGems
    # ignore GEM_PATH when resolving dependencies
    assert "gem install --local --no-document" in script
    assert "--install-dir" not in script
    assert "--ignore-dependencies" not in script
    # bin stubs land in /usr/bin and get a stable interpreter path
    assert '--bindir "${CRAFT_PART_INSTALL}/usr/bin"' in script
    assert "sed -i '1s|.*|#!/usr/bin/ruby|'" in script
    # nothing under /usr/share may be executable (UNI201)
    assert (
        f'find "${{CRAFT_PART_INSTALL}}{GEM_PREFIX}" -type f -exec chmod a-x {{}} +'
        in commands
    )
    # the gem archive copy never ships
    assert f'rm -rf "${{CRAFT_PART_INSTALL}}{GEM_PREFIX}/cache"' in commands
    assert "native extensions are not supported" in script


def test_get_slices(plugin):
    assert plugin.get_slices(set(), "my-part", is_multi_part=False) == {}


@pytest.mark.parametrize("missing", ["ruby", "gem"])
def test_validator_requires_toolchain(monkeypatch, plugin, missing):
    def fake_execute(self, cmd: str) -> str:
        if cmd.startswith(missing):
            raise subprocess.CalledProcessError(127, cmd)
        return "3.3.0"

    monkeypatch.setattr(RubyPluginEnvironmentValidator, "_execute", fake_execute)
    validator = RubyPluginEnvironmentValidator(
        part_name="my-part", env="", properties=plugin._options
    )

    with pytest.raises(errors.PluginEnvironmentValidationError, match=missing):
        validator.validate_environment()


def test_validator_passes_with_toolchain(monkeypatch, plugin):
    monkeypatch.setattr(
        RubyPluginEnvironmentValidator, "_execute", lambda self, cmd: "3.3.0"
    )
    validator = RubyPluginEnvironmentValidator(
        part_name="my-part", env="", properties=plugin._options
    )

    validator.validate_environment()
