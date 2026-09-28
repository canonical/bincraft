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
    PackageSliceDefinition,
    Slice,
)


@pytest.mark.parametrize(
    ("psd", "expected_yaml"),
    [
        pytest.param(
            PackageSliceDefinition(
                package="empty-pkg",
                essential=[],
                slices={
                    "copyright": Slice(
                        contents={"/usr/share/doc/empty-pkg/copyright": None}
                    ),
                },
            ),
            textwrap.dedent(
                """\
                # This is an automatically generated package slice definition file for use with Chisel.
                # In order to finalize it, you need to verify the contents, add dependencies as 'essential' keys, and test the slices.
                # See https://ubuntu.com/chisel/docs/latest/ for information on slicing a package.
                package: empty-pkg
                slices:
                  copyright:
                    contents:
                      /usr/share/doc/empty-pkg/copyright:
                """
            ),
            id="empty",
        ),
        pytest.param(
            PackageSliceDefinition(
                package="my-pkg",
                essential=["my-pkg_copyright"],
                slices={
                    "bin": Slice(contents={"/usr/bin/my-bin": None}),
                    "copyright": Slice(
                        contents={"/usr/share/doc/my-pkg/copyright": None}
                    ),
                },
            ),
            textwrap.dedent(
                """\
                # This is an automatically generated package slice definition file for use with Chisel.
                # In order to finalize it, you need to verify the contents, add dependencies as 'essential' keys, and test the slices.
                # See https://ubuntu.com/chisel/docs/latest/ for information on slicing a package.
                package: my-pkg
                essential:
                - my-pkg_copyright
                slices:
                  bin:
                    contents:
                      /usr/bin/my-bin:
                  copyright:
                    contents:
                      /usr/share/doc/my-pkg/copyright:
                """
            ),
            id="simple",
        ),
    ],
)
def test_to_yaml_string(psd: PackageSliceDefinition, expected_yaml: str) -> None:
    yaml_str = psd.to_yaml_string()

    assert yaml_str == expected_yaml
    # Since we add comments, verify the YAML is still valid.
    assert PackageSliceDefinition.unmarshal(yaml.safe_load(yaml_str)) == psd


def test_to_yaml_file(tmp_path: Path) -> None:
    psd = PackageSliceDefinition(
        package="test-pkg",
        essential=["test-pkg_copyright"],
        slices={
            "copyright": Slice(
                contents={"/usr/share/doc/test-pkg/copyright": None},
            )
        },
    )
    dest = tmp_path / "test-pkg-generated.yaml"

    psd.to_yaml_file(dest)

    assert dest.is_file()
    assert dest.read_text() == psd.to_yaml_string()
