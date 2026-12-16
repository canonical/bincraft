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
"""Package slices file models for Bincraft."""

from __future__ import annotations

import textwrap
from typing import TYPE_CHECKING, Any

import pydantic
import yaml
from craft_application.models import CraftBaseModel
from typing_extensions import override

if TYPE_CHECKING:
    import pathlib

_PACKAGE_SLICES_FILE_HEADER = textwrap.dedent(
    """\
    # This is an automatically generated package slices file for use with Chisel.
    # In order to finalize it, you need to verify the contents, add dependencies as 'essential' keys, and test the slices.
    # See https://ubuntu.com/chisel/docs/latest/ for information on slicing a package.
    """
)


class _SliceYamlDumper(yaml.SafeDumper):
    """Custom YAML dumper for empty values without an explicit 'null' key."""


def _represent_none(dumper: yaml.SafeDumper, _data: object) -> yaml.Node:
    """Represent empty values without an explicit 'null' key.

    This follows Chisel's documented YAML style.
    """
    return dumper.represent_scalar("tag:yaml.org,2002:null", "")


_SliceYamlDumper.add_representer(type(None), _represent_none)


class Slice(CraftBaseModel):
    """Definition of a single chisel slice.

    Note that this is not a comprehensive model. It only has keys used by Bincraft.
    """

    contents: dict[str, Any] = pydantic.Field(default_factory=dict)


class PackageSlicesFile(CraftBaseModel):
    """Chisel package slices file.

    Note that this is not a comprehensive model. It only has keys used by Bincraft.

    Source: https://github.com/canonical/chisel/blob/4cad4107c78a3f78695a7e4f8b698144e61dea73/internal/setup/yaml.go
    """

    package: str
    slices: dict[str, Slice] = pydantic.Field(default_factory=dict)

    @override
    def to_yaml_string(self) -> str:
        """Format the package slices file as a Chisel-compatible YAML string.

        Adds comments on how to finalize the package slices file.
        """
        data = self.marshal()

        yaml_content = yaml.dump(data, Dumper=_SliceYamlDumper, sort_keys=False)

        return f"{_PACKAGE_SLICES_FILE_HEADER}{yaml_content}"

    @override
    def to_yaml_file(self, path: pathlib.Path) -> None:
        """Write the package slices file to a YAML file."""
        path.write_text(self.to_yaml_string())
