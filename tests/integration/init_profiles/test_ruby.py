#  This file is part of bincraft.
#
#  Copyright 2025 Canonical Ltd.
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
"""Tests for the 'ruby' init profile."""

from pathlib import Path
from textwrap import dedent
from typing import NamedTuple

import pytest
import yaml
from bincraft.init_profiles import ruby
from craft_cli.pytest_plugin import raises_craft_error


# For testing transparent handling of projects with either a Gemfile or Gemfile.lock
class Manifest(NamedTuple):
    kind: str
    path: Path
    content: str


@pytest.fixture(params=["Gemfile", "Gemfile.lock", "gems.rb", "gems.locked"])
def dependency_manifest(request):
    """Automatically runs tests for both the Gemfile and Gemfile.lock."""
    filename = request.param
    base_path = Path(__file__).parent / "test_ruby"
    file_path = base_path / filename

    return Manifest(kind=filename, path=file_path, content=file_path.read_text())


def test_get_gem_info_missing(tmp_path):
    """Need either Gemfile or Gemfile.lock."""
    with raises_craft_error(match=r"^Could not find a Gemfile or lockfile"):
        ruby.get_gem_info(tmp_path)


def test_get_gem_info_malformed(tmp_path):
    gemfile = tmp_path / "Gemfile"
    gemfile.write_text("invalid")

    with raises_craft_error(match=r"^Failed to resolve dependencies"):
        ruby.get_gem_info(tmp_path)


def test_get_gem_info_error(tmp_path):
    """Legitimate dependency resolutioin errors should be propagated to output"""
    gemfile = tmp_path / "Gemfile"
    gemfile.write_text(
        dedent("""\
        source "https://rubygems.org"

        gem "sinatra", "> 3"
        gem "rack", "< 2"  # incompatible with sinatra's requirements
    """)
    )

    with raises_craft_error(
        # Bundler 2.4 / Bundler 2.3
        details=r"version solving has failed|could not find compatible version",
    ):
        ruby.get_gem_info(tmp_path)


def test_get_gem_info_gemfile(tmp_path, dependency_manifest):
    gemfile = tmp_path / dependency_manifest.kind
    gemfile.write_text(dependency_manifest.content)

    gem_list = ruby.get_gem_info(tmp_path)
    gem_names = [gem_info["name"] for gem_info in gem_list]
    expected_gems = [
        "base64",
        "logger",
        "mustermann",
        "nio4r",
        "puma",
        "rack",
        "rack-protection",
        "rack-session",
        "tilt",
        "sinatra",
    ]
    # bundler is needed to interpret the Gemfile (but not Gemfile.lock)
    if dependency_manifest.kind in ("Gemfile", "gems.rb"):
        expected_gems.insert(1, "bundler")
    else:
        expected_gems.insert(2, "ruby2_keywords")
    assert gem_names == expected_gems


def test_get_ruby_project_parts(tmp_path, dependency_manifest):
    gemfile = tmp_path / dependency_manifest.kind
    gemfile.write_text(dependency_manifest.content)

    # Resolve dependencies and convert to parts YAML
    parts_yaml = ruby.get_ruby_project_parts("foo", tmp_path)
    parts_dict = yaml.safe_load(parts_yaml)
    parts = parts_dict["parts"]

    # All parts included
    assert len(parts) >= 11
    # Package source URLs and versions fully resolved
    assert parts["rack-session"]["source"] == "https://github.com/rack/rack-session"
    # Package with dependencies
    assert parts["puma"]["after"] == ["nio4r"]
    # Package without depenedncies
    assert "after" not in parts["base64"]
    # Direct dependencies should be explicitly listed
    assert parts["foo"]["after"] == ["puma", "sinatra"]
