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
"""Integration tests for the 'flutter' init profile."""

from __future__ import annotations

from bincraft.init_profiles import dart
from craft_application.util import yaml


def test_flutter_pubspec_parts(tmp_path):
    app_dir = tmp_path / "packages" / "app"
    app_dir.mkdir(parents=True)
    (app_dir / "pubspec.yaml").write_text("name: app")

    shared_dir = tmp_path / "packages" / "shared"
    shared_dir.mkdir(parents=True)
    (shared_dir / "pubspec.yaml").write_text("name: shared")

    # Nested pubspecs under a detected package should be ignored.
    tooling_dir = shared_dir / "tooling"
    tooling_dir.mkdir(parents=True)
    (tooling_dir / "pubspec.yaml").write_text("name: tooling")

    parts_yaml = dart.get_pubspec_project_parts(tmp_path, plugin_name="flutter")
    parts = yaml.safe_yaml_load(parts_yaml)

    assert parts == {
        "app": {
            "plugin": "flutter",
            "source": ".",
            "after": ["flutter"],
            "source-subdir": "packages/app",
        },
        "shared": {
            "plugin": "flutter",
            "source": ".",
            "after": ["flutter"],
            "source-subdir": "packages/shared",
        },
    }
