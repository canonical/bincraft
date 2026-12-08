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

import pydantic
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
        pytest.param(
            PackageSlicesFile(
                package="js-greeter",
                essential={"bin-js-greeter_copyright": None},
                slices={
                    "libs": Slice(
                        essential={
                            "bin-js-dep_libs": None,
                            "bin-js-core_libs": None,
                        },
                        contents={
                            "/usr/share/nodejs/greeter/package.json": None,
                            "/usr/share/nodejs/greeter/node_modules/dep": {
                                "symlink": "../../dep"
                            },
                            "/usr/share/nodejs/greeter/lib/**": None,
                        },
                    ),
                    "scripts": Slice(
                        essential={
                            "nodejs_bins": {"arch": ["amd64", "arm64"]},
                            "bin-js-greeter_libs": None,
                        },
                        contents={"/usr/bin/greet": None},
                    ),
                    "copyright": Slice(
                        contents={"/usr/share/doc/js-greeter/LICENSE": None}
                    ),
                },
            ),
            textwrap.dedent(
                """\
                # This is an automatically generated package slices file for use with Chisel.
                # In order to finalize it, you need to verify the contents, add dependencies as 'essential' keys, and test the slices.
                # See https://ubuntu.com/chisel/docs/latest/ for information on slicing a package.
                package: js-greeter
                essential:
                  bin-js-greeter_copyright:
                slices:
                  libs:
                    essential:
                      bin-js-core_libs:
                      bin-js-dep_libs:
                    contents:
                      /usr/share/nodejs/greeter/lib/**:
                      /usr/share/nodejs/greeter/node_modules/dep: {symlink: ../../dep}
                      /usr/share/nodejs/greeter/package.json:
                  scripts:
                    essential:
                      bin-js-greeter_libs:
                      nodejs_bins: {arch: [amd64, arm64]}
                    contents:
                      /usr/bin/greet:
                  copyright:
                    contents:
                      /usr/share/doc/js-greeter/LICENSE:
                """
            ),
            id="essentials-and-options",
        ),
        pytest.param(
            PackageSlicesFile(
                package="js-greeter",
                store="bin",
                default_track="1.0-26.04",
                slices={"libs": Slice(contents={"/usr/share/nodejs/greeter/**": None})},
            ),
            textwrap.dedent(
                """\
                # This is an automatically generated package slices file for use with Chisel.
                # In order to finalize it, you need to verify the contents, add dependencies as 'essential' keys, and test the slices.
                # See https://ubuntu.com/chisel/docs/latest/ for information on slicing a package.
                package: js-greeter
                store: bin
                default-track: 1.0-26.04
                slices:
                  libs:
                    contents:
                      /usr/share/nodejs/greeter/**:
                """
            ),
            id="store",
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


def test_to_yaml_string_sorts_entries_bytewise() -> None:
    # chisel-releases checks the order with LC_COLLATE=C.
    paths = ["/a/b", "/a/_x", "/a/B", "/a-b", "/a/a", "/a/\u00e9", "/a/b/c", "/a/b-c"]
    package_slices_file = PackageSlicesFile(
        package="my-pkg",
        slices={"libs": Slice(contents=dict.fromkeys(paths))},
    )

    data = yaml.safe_load(package_slices_file.to_yaml_string())

    assert list(data["slices"]["libs"]["contents"]) == sorted(
        paths, key=lambda path: path.encode()
    )


def test_to_yaml_string_keeps_the_order_of_slices() -> None:
    package_slices_file = PackageSlicesFile(
        package="my-pkg",
        slices={
            "scripts": Slice(contents={"/usr/bin/tool": None}),
            "libs": Slice(contents={"/usr/lib/tool.so": None}),
            "copyright": Slice(contents={"/usr/share/doc/my-pkg/copyright": None}),
        },
    )

    data = yaml.safe_load(package_slices_file.to_yaml_string())

    assert list(data["slices"]) == ["scripts", "libs", "copyright"]


def test_to_yaml_string_keeps_options_on_the_line_of_a_long_path() -> None:
    path = "/usr/share/nodejs/@a-rather-long-scope/a-rather-long-package-name/node_modules/@scope/dep"
    package_slices_file = PackageSlicesFile(
        package="my-pkg",
        slices={"libs": Slice(contents={path: {"symlink": "../../../../@scope/dep"}})},
    )

    yaml_str = package_slices_file.to_yaml_string()

    assert f"      {path}: {{symlink: ../../../../@scope/dep}}\n" in yaml_str


@pytest.mark.parametrize(
    "fields",
    [
        pytest.param({"store": "bin"}, id="store-only"),
        pytest.param({"default-track": "1.0-26.04"}, id="track-only"),
    ],
)
def test_store_and_default_track_go_together(fields: dict[str, str]) -> None:
    with pytest.raises(pydantic.ValidationError, match="must be set together"):
        PackageSlicesFile.unmarshal({"package": "my-pkg", **fields})


def test_marshal_omits_what_is_empty() -> None:
    package_slices_file = PackageSlicesFile(
        package="my-pkg",
        essential={},
        slices={"libs": Slice(essential={}, contents={"/usr/lib/tool.so": None})},
    )

    assert package_slices_file.marshal() == {
        "package": "my-pkg",
        "slices": {"libs": {"contents": {"/usr/lib/tool.so": None}}},
    }


def test_unmarshal_published_file() -> None:
    # A file as a release holds it, with the keys that Bincraft does not write.
    published = textwrap.dedent(
        """\
        package: js-greeter
        store: bin
        default-track: "1.0-26.04"
        essential:
          bin-js-greeter_copyright:
        slices:
          libs:
            essential:
              bin-js-dep_libs:
            contents:
              /usr/share/nodejs/greeter/node_modules/dep: {symlink: ../../dep}
          copyright:
            contents:
              /usr/share/doc/js-greeter/LICENSE:
        """
    )

    package_slices_file = PackageSlicesFile.unmarshal(yaml.safe_load(published))

    assert package_slices_file.store == "bin"
    assert package_slices_file.default_track == "1.0-26.04"
    assert package_slices_file.essential == {"bin-js-greeter_copyright": None}
    assert package_slices_file.slices["libs"].essential == {"bin-js-dep_libs": None}
    assert yaml.safe_load(package_slices_file.to_yaml_string()) == yaml.safe_load(
        published
    )
