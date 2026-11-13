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

import textwrap
from pathlib import Path

import pytest
import yaml
from bincraft.models.slice import (
    PackageSlicesFile,
    Slice,
)


@pytest.mark.parametrize(
    ("package_slices_file", "expected_yaml"),
    [
        pytest.param(
            PackageSlicesFile(
                package="empty-pkg",
                slices={},
            ),
            textwrap.dedent(
                """\
                # This is an automatically generated package slices file for use with Chisel.
                # In order to finalize it, you need to verify the contents, add dependencies as 'essential' keys, and test the slices.
                # See https://ubuntu.com/chisel/docs/latest/ for information on slicing a package.
                package: empty-pkg
                slices: {}
                """
            ),
            id="empty",
        ),
        pytest.param(
            PackageSlicesFile(
                package="my-pkg",
                slices={
                    "bins": Slice(contents={"/usr/bin/my-bin": None}),
                },
            ),
            textwrap.dedent(
                """\
                # This is an automatically generated package slices file for use with Chisel.
                # In order to finalize it, you need to verify the contents, add dependencies as 'essential' keys, and test the slices.
                # See https://ubuntu.com/chisel/docs/latest/ for information on slicing a package.
                package: my-pkg
                slices:
                  bins:
                    contents:
                      /usr/bin/my-bin:
                """
            ),
            id="simple",
        ),
    ],
)
def test_to_yaml_string(
    package_slices_file: PackageSlicesFile, expected_yaml: str
) -> None:
    yaml_str = package_slices_file.to_yaml_string()

    assert yaml_str == expected_yaml
    # Since we add comments, verify the YAML is still valid.
    assert PackageSlicesFile.unmarshal(yaml.safe_load(yaml_str)) == package_slices_file


def test_to_yaml_file(tmp_path: Path) -> None:
    package_slices_file = PackageSlicesFile(
        package="test-pkg",
        slices={
            "bins": Slice(
                contents={"/usr/bin/test-bin": None},
            )
        },
    )
    dest = tmp_path / "test-pkg-generated.yaml"

    package_slices_file.to_yaml_file(dest)

    assert dest.is_file()
    assert dest.read_text() == package_slices_file.to_yaml_string()
