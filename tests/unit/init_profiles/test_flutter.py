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
"""Tests for the 'flutter' init profile."""

from __future__ import annotations

import pathlib

import bincraft
from bincraft.init_profiles import dart
from craft_application.util import yaml


def test_get_flutter_bincraft_version(tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: app")

    assert dart.get_pubspec_bincraft_version("1.2.3", tmp_path) == "1.2.3"


def test_get_flutter_project_parts(tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: app")

    parts_yaml = dart.get_pubspec_project_parts(tmp_path, "flutter")
    parts = yaml.safe_yaml_load(parts_yaml)

    assert parts["app"] == {
        "plugin": "flutter",
        "source": ".",
        "after": ["flutter"],
    }


def test_flutter_template_name_has_no_prefix(init_service, tmp_path):
    (tmp_path / "pubspec.yaml").write_text("name: app")
    template_dir = pathlib.Path(bincraft.__file__).parent / "templates/flutter"

    init_service.initialise_project(
        project_dir=tmp_path,
        project_name="my-app",
        template_dir=template_dir,
    )

    generated = yaml.safe_yaml_load((tmp_path / "bincraft.yaml").read_text())
    assert generated["name"] == "my-app"
