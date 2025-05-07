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

import textwrap
from unittest.mock import ANY

import yaml
from sourcecraft.init_profiles import rust


def test_get_parts(tmp_path):
    cargo_toml = tmp_path / "Cargo.toml"
    cargo_toml.write_text(
        textwrap.dedent(
            """\
            [package]
            name = "integration-test"
            version = "0.1.2"
            edition = "2021"

            # See more keys and their definitions at https://doc.rust-lang.org/cargo/reference/manifest.html

            [dependencies]
            equivalent = "1.0.2"
            hashbrown = "0.15.3"

            [profile.release]
            codegen-units = 1
            lto = "fat"
            strip = true
            panic = "abort"
            """
        )
    )

    main_path = tmp_path / "src" / "main.rs"
    main_path.parent.mkdir(exist_ok=True)
    main_path.write_text("fn main() {}")

    parts = rust.get_rust_project_parts("project-name", tmp_path)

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
        "source-tag": "0.15.3",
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
