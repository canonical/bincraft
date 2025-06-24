#  This file is part of sourcecraft.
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
"""Tests for the 'rust' init profile."""

import shutil
from pathlib import Path
from unittest.mock import ANY

import yaml
from sourcecraft.init_profiles import rust


def test_get_parts():
    project_path = Path(__file__).parent / "test_rust/integration-test"
    parts = rust.get_rust_project_parts("project-name", project_path)

    data = yaml.safe_load(parts)
    parts_data = data.get("parts", {})
    assert parts_data["equivalent"] == {
        "source": "https://github.com/indexmap-rs/equivalent",
        "source-type": "git",
        "source-tag": "1.0.2",
        "source-depth": 1,
        "plugin": "cargo-use",
    }
    assert parts_data["hashbrown"] == {
        "source": "https://github.com/rust-lang/hashbrown",
        "source-type": "git",
        "source-tag": "0.15.4",
        "source-depth": 1,
        "plugin": "cargo-use",
    }
    assert parts_data["project-name"] == {
        "source": ".",
        "plugin": "rust",
        "build-packages": [
            "cargo",
            "rustc",
        ],
        "build-environment": [
            {"CARGO_NET_OFFLINE": "true"},
        ],
        "after": ANY,
    }
    after = parts_data["project-name"]["after"]
    assert "equivalent" in after
    assert "hashbrown" in after


def test_get_parts_no_cargo_lock(tmp_path):
    """Check that get_rust_project_parts() works in the absence of Cargo.lock."""
    project_path = tmp_path / "integration-test"
    shutil.copytree(Path(__file__).parent / "test_rust/integration-test", project_path)
    cargo_lock = project_path / "Cargo.lock"
    assert cargo_lock.is_file()
    cargo_lock.unlink()

    parts = rust.get_rust_project_parts("project-name", project_path)

    data = yaml.safe_load(parts)
    parts_data = data.get("parts", {})

    # Since the dependencies aren't pinned/locked, the actual versions will vary over
    # time - for this test, it's enough to check that the parts are there.
    assert "equivalent" in parts_data
    assert "hashbrown" in parts_data

    after = parts_data["project-name"]["after"]
    assert "equivalent" in after
    assert "hashbrown" in after
