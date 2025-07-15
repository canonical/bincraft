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

import json
import subprocess
import textwrap

import pytest
from craft_cli import CraftError
from sourcecraft.init_profiles import rust

_RUST_METADATA = {
    "packages": [
        {
            "name": "package1",
        },
        {
            "name": "package2",
            "version": "0.2.0",
            "source": "source2",
        },
        {
            "name": "package3",
            "version": "0.3.0",
            "source": "source3",
            "repository": "repository3",
        },
    ]
}

_RUST_PARTS = textwrap.dedent(
    """\
     parts:
       package2:
         source: source2
         source-type: git
         source-tag: 0.2.0
         source-depth: 1
         plugin: cargo-use
       package3:
         source: repository3
         source-type: git
         source-tag: 0.3.0
         source-depth: 1
         plugin: cargo-use
       rust-project:
         source: .
         plugin: rust
         build-packages:
         - cargo
         - rustc
         build-environment:
         - CARGO_NET_OFFLINE: 'true'
         after:
         - package2
         - package3
    """
)


def test_get_rust_project_parts(tmp_path, mocker):
    mocker.patch(
        "sourcecraft.init_profiles.rust._get_metadata", return_value=_RUST_METADATA
    )
    res = rust.get_rust_project_parts("rust-project", tmp_path)
    assert res == _RUST_PARTS


def test_get_rust_project_parts_no_packages(tmp_path, mocker):
    mocker.patch(
        "sourcecraft.init_profiles.rust._get_metadata", return_value={"packages": []}
    )
    res = rust.get_rust_project_parts("rust-project", tmp_path)
    assert res == textwrap.dedent(
        """\
        parts:
          rust-project:
            source: .
            plugin: rust
            build-packages:
            - cargo
            - rustc
            build-environment:
            - CARGO_NET_OFFLINE: 'true'
            after: []
        """
    )


def test_get_rust_project_parts_missing_cargo(tmp_path, mocker):
    mocker.patch("sourcecraft.init_profiles.rust._run", side_effect=OSError)
    with pytest.raises(CraftError) as error:
        rust.get_rust_project_parts("rust-project", tmp_path)
    assert str(error.value) == "cargo is not installed"


def test_get_rust_project_parts_missing_cargo_toml(tmp_path, mocker):
    mocker.patch(
        "sourcecraft.init_profiles.rust._run",
        side_effect=subprocess.CalledProcessError(101, "command"),
    )
    with pytest.raises(CraftError) as error:
        rust.get_rust_project_parts("rust-project", tmp_path)
    assert str(error.value) == "Cannot collect metadata for the project"


def test_get_rust_project_parts_bad_metadata(tmp_path, mocker):
    fake_doc = mocker.MagicMock()
    mocker.patch(
        "sourcecraft.init_profiles.rust._run",
        side_effect=json.JSONDecodeError("cannot decode", fake_doc, 42),
    )
    with pytest.raises(json.JSONDecodeError) as error:
        rust.get_rust_project_parts("rust-project", tmp_path)
    assert str(error.value) == "cannot decode: line 1 column 1 (char 42)"


@pytest.mark.parametrize(
    ("has_cargo_lock", "expected_cmd_line"),
    [
        pytest.param(
            False, ["cargo", "metadata", "--format-version", "1"], id="no cargo.lock"
        ),
        pytest.param(
            True,
            ["cargo", "metadata", "--format-version", "1", "--locked"],
            id="yes cargo.lock",
        ),
    ],
)
def test_get_metadata_cmd_line(tmp_path, mocker, has_cargo_lock, expected_cmd_line):
    if has_cargo_lock:
        (tmp_path / "Cargo.lock").touch()

    mocked_run = mocker.patch.object(rust, "_run", return_value="{}")

    result = rust._get_metadata(tmp_path)
    assert result == {}

    mocked_run.assert_called_once_with(expected_cmd_line, tmp_path)
