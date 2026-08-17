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
"""Tests for the 'rust' init profile."""

import json
import subprocess
import textwrap

import pytest
from bincraft.init_profiles import rust
from cargo_metadata import Metadata as CargoMetadata
from craft_cli import CraftError

_RUST_METADATA = CargoMetadata.model_validate(
    {
        "packages": [
            {
                "name": "package1",
                "version": "0.1.0",
                "id": "path+file:///workspace/package1#package1@0.1.0",
                "manifest_path": "/workspace/package1/Cargo.toml",
                "edition": "2024",
                "dependencies": [
                    {
                        "name": "package2",
                        "source": "registry+https://github.com/rust-lang/crates.io-index",
                        "req": "^0.2.0",
                        "optional": "false",
                        "uses_default_features": "true",
                    },
                    {
                        "name": "package3",
                        "source": "source3",
                        "req": "^0.3.0",
                        "optional": "false",
                        "uses_default_features": "true",
                    },
                ],
            },
            {
                "name": "package2",
                "version": "0.2.0",
                "source": "registry+https://github.com/rust-lang/crates.io-index",
                "id": "registry+https://github.com/rust-lang/crates.io-index#package2@0.2.0",
                "manifest_path": "/cargo_home/registry/src/index.crates.io-1949cf8c6b5b557f/package2-0.2.0/Cargo.toml",
                "edition": "2021",
            },
            {
                "name": "package3",
                "version": "0.3.0",
                "source": "source3",
                "repository": "repository3",
                "id": "registry+repository3#package3@0.3.0",
                "manifest_path": "/cargo_home/registry/src/repository3/package3-0.3.0/Cargo.toml",
                "edition": "2015",
            },
        ],
        "workspace_members": ["path+file:///workspace/package1#package1@0.1.0"],
        "workspace_default_members": ["path+file:///workspace/package1#package1@0.1.0"],
        "workspace_root": "/workspace",
        "version": 1,
        "target_directory": "/target",
    }
)


_RUST_PARTS = textwrap.dedent(
    """\
     parts:
       rust-package1:
         source: .
         plugin: rust
         rust-path: /workspace/package1/Cargo.toml
         build-slices:
         - bin-rust-package2_dev
         - bin-rust-package3_dev
    """
)


def test_get_rust_project_parts(tmp_path, mocker):
    mocker.patch(
        "bincraft.init_profiles.rust._get_metadata", return_value=_RUST_METADATA
    )
    res = rust.get_rust_project_parts("rust-project", tmp_path)
    assert res == _RUST_PARTS


def test_get_rust_project_parts_missing_cargo(tmp_path, mocker):
    mocker.patch("bincraft.init_profiles.rust._run", side_effect=OSError)
    with pytest.raises(CraftError) as error:
        rust.get_rust_project_parts("rust-project", tmp_path)
    assert str(error.value) == "cargo is not installed"


def test_get_rust_project_parts_missing_cargo_toml(tmp_path, mocker):
    mocker.patch(
        "bincraft.init_profiles.rust._run",
        side_effect=subprocess.CalledProcessError(101, "command"),
    )
    with pytest.raises(CraftError) as error:
        rust.get_rust_project_parts("rust-project", tmp_path)
    assert str(error.value) == "Cannot collect metadata for the project"


def test_get_rust_project_parts_bad_metadata(tmp_path, mocker):
    fake_doc = mocker.MagicMock()
    mocker.patch(
        "bincraft.init_profiles.rust._run",
        side_effect=json.JSONDecodeError("cannot decode", fake_doc, 42),
    )
    with pytest.raises(json.JSONDecodeError) as error:
        rust.get_rust_project_parts("rust-project", tmp_path)
    assert str(error.value) == "cannot decode: line 1 column 1 (char 42)"
