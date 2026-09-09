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
"""Package slice definition models for Bincraft."""

from __future__ import annotations

import pathlib
import textwrap
from typing import Any

import pydantic
import yaml
from craft_application.models import CraftBaseModel
from typing_extensions import override

_PSD_HEADER = textwrap.dedent(
    """\
    # This is an automatically generated package slice definition file for Chisel.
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
    return dumper.represent_scalar("tag:yaml.org,2002:null", "")  # pyright: ignore[reportUnknownMemberType]


_SliceYamlDumper.add_representer(type(None), _represent_none)


class SlicePath(CraftBaseModel):
    """Specification for a path within a slice definition."""

    make: bool | None = None
    mode: str | int | None = None
    copy: str | None = None
    text: str | None = None
    symlink: str | None = None
    mutable: bool | None = None
    until: str | None = None
    arch: str | list[str] | None = None
    generate: str | None = None
    prefer: str | None = None


class Slice(CraftBaseModel):
    """Definition of a single chisel slice."""

    hint: str | None = None
    essential: list[str] | dict[str, Any] = pydantic.Field(default_factory=list)
    contents: dict[str, Any] = pydantic.Field(default_factory=dict)
    mutate: str | None = None
    v3_essential: dict[str, Any] | None = None


class PackageSliceDefinition(CraftBaseModel):
    """Chisel package slice definition.

    Source: https://github.com/canonical/chisel/blob/4cad4107c78a3f78695a7e4f8b698144e61dea73/internal/setup/yaml.go
    """

    package: str
    archive: str | None = None
    store: str | None = None
    default_track: str | None = None
    essential: list[str] | dict[str, Any] = pydantic.Field(default_factory=list)
    slices: dict[str, Slice] = pydantic.Field(default_factory=dict)
    v3_essential: dict[str, Any] | None = None

    @override
    def to_yaml_string(self) -> str:
        """Format the PSD as a Chisel-compatible YAML string.

        Adds comments on how to finalize the PSD.
        """
        data = self.marshal()

        # Remove empty essential list if it wasn't populated
        if not data.get("essential"):
            data.pop("essential", None)

        yaml_content = yaml.dump(data, Dumper=_SliceYamlDumper, sort_keys=False)
        yaml_content = yaml_content.replace(
            "TODO:\n",
            "TODO: # change this to the copyright file for the source\n",
        )

        return f"{_PSD_HEADER}{yaml_content}"

    @override
    def to_yaml_file(self, path: pathlib.Path) -> None:
        """Write the PSD to a YAML file."""
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(self.to_yaml_string())
