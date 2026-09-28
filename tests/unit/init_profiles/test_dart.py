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
"""Tests for the 'dart' init profile."""

from __future__ import annotations

import datetime
import pathlib

import bincraft
import craft_cli
import pytest
from bincraft.init_profiles import dart
from craft_application.util import yaml


def test_find_pubspec_dirs(tmp_path, emitter):
    (tmp_path / "pubspec.yaml").write_text("name: mime")
    nested_dir = tmp_path / "packages" / "shared"
    nested_dir.mkdir(parents=True)
    (nested_dir / "pubspec.yaml").write_text("name: shared")

    pubspec_dirs = dart._find_pubspec_dirs(tmp_path)

    assert pubspec_dirs == [tmp_path]
    emitter.assert_debug("Found 1 pubspec.yaml file(s).")


def test_find_pubspec_dirs_skip_nested_pubspec(tmp_path, emitter):
    parent_dir = tmp_path / "packages" / "shared"
    parent_dir.mkdir(parents=True)
    (parent_dir / "pubspec.yaml").write_text("name: shared")
    child_dir = parent_dir / "tooling"
    child_dir.mkdir(parents=True)
    (child_dir / "pubspec.yaml").write_text("name: tooling")

    pubspec_dirs = dart._find_pubspec_dirs(tmp_path)

    assert pubspec_dirs == [parent_dir]
    emitter.assert_debug("Found 1 pubspec.yaml file(s).")


def test_find_pubspec_dirs_missing_pubspec(tmp_path):
    with pytest.raises(
        craft_cli.errors.CraftError, match="Could not find a 'pubspec.yaml' file"
    ):
        dart._find_pubspec_dirs(tmp_path)


def test_get_pubspec_name(tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: shared")

    assert dart._get_pubspec_name(tmp_path) == "shared"


def test_get_pubspec_name_missing_name(tmp_path):
    (tmp_path / "pubspec.yaml").write_text("environment:\n  sdk: ^3.0.0")

    with pytest.raises(
        craft_cli.errors.CraftError, match="Could not determine the package name"
    ):
        dart._get_pubspec_name(tmp_path)


def test_get_pubspec_bincraft_version_with_root_pubspec(tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: mime\nversion: 0.7.5")

    assert dart.get_pubspec_bincraft_version("1.2.3", tmp_path) == "0.7.5"


def test_get_pubspec_bincraft_version_without_pubspec_version(tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: mime")

    assert dart.get_pubspec_bincraft_version("1.2.3", tmp_path) == "1.2.3"


def test_get_pubspec_project_name_with_root_pubspec(tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: snapd")

    assert dart.get_pubspec_project_name("dart-my-project", tmp_path) == "snapd"


def test_get_pubspec_project_name_without_root_pubspec(tmp_path):
    assert (
        dart.get_pubspec_project_name("dart-my-project", tmp_path) == "dart-my-project"
    )


def test_get_pubspec_bincraft_version_without_root_pubspec(tmp_path, monkeypatch):
    class _FakeDate(datetime.date):
        @classmethod
        def today(cls):
            return cls(2026, 8, 5)

    monkeypatch.setattr(dart.datetime, "date", _FakeDate)

    assert dart.get_pubspec_bincraft_version("1.2.3", tmp_path) == "20260805"


def test_get_pubspec_project_parts_dart(tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: mime")

    parts_yaml = dart.get_pubspec_project_parts(tmp_path, plugin_name="dart")
    parts = yaml.safe_yaml_load(parts_yaml)

    assert parts["mime"] == {
        "plugin": "dart",
        "source": ".",
        "after": ["dart"],
    }


def test_get_pubspec_project_parts_dart_without_root_pubspec(tmp_path):
    tool_dir = tmp_path / "tool"
    tool_dir.mkdir(parents=True)
    (tool_dir / "pubspec.yaml").write_text("name: readme_update")
    pkg_dir = tmp_path / "pkgs" / "mime"
    pkg_dir.mkdir(parents=True)
    (pkg_dir / "pubspec.yaml").write_text("name: mime")

    parts_yaml = dart.get_pubspec_project_parts(tmp_path, plugin_name="dart")
    parts = yaml.safe_yaml_load(parts_yaml)

    assert parts == {
        "mime": {
            "plugin": "dart",
            "source": ".",
            "after": ["dart"],
            "source-subdir": "pkgs/mime",
        },
        "readme_update": {
            "plugin": "dart",
            "source": ".",
            "after": ["dart"],
            "source-subdir": "tool",
        },
    }


def test_dart_template_name_has_prefix(init_service, tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: mime")
    template_dir = pathlib.Path(bincraft.__file__).parent / "templates/dart"

    init_service.initialise_project(
        project_dir=tmp_path,
        project_name="my-app",
        template_dir=template_dir,
    )

    generated = yaml.safe_yaml_load((tmp_path / "bincraft.yaml").read_text())
    assert generated["name"] == "dart-my-app"
