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

import pathlib
import textwrap
from typing import Any, cast

import pydantic
import yaml
from craft_application.models import CraftBaseModel
from typing_extensions import Self, override

_PACKAGE_SLICES_FILE_HEADER = textwrap.dedent(
    """\
    # This is an automatically generated package slices file for use with Chisel.
    # In order to finalize it, you need to verify the contents, add dependencies as 'essential' keys, and test the slices.
    # See https://ubuntu.com/chisel/docs/latest/ for information on slicing a package.
    """
)


class _SliceYamlDumper(yaml.SafeDumper):
    """Custom YAML dumper that follows the style of chisel-releases."""


class _InlineMap(dict[str, Any]):
    """A mapping written on one line, such as ``{symlink: ../../foo}``."""


def _represent_none(dumper: yaml.SafeDumper, _data: object) -> yaml.Node:
    """Represent empty values without an explicit 'null' key.

    This follows Chisel's documented YAML style.
    """
    return dumper.represent_scalar("tag:yaml.org,2002:null", "")


def _represent_inline_map(dumper: yaml.SafeDumper, data: _InlineMap) -> yaml.Node:
    """Represent the options of a path or of an essential on a single line."""
    return dumper.represent_mapping("tag:yaml.org,2002:map", data, flow_style=True)


_SliceYamlDumper.add_representer(type(None), _represent_none)
_SliceYamlDumper.add_representer(_InlineMap, _represent_inline_map)


def _sorted_entries(entries: dict[str, Any]) -> dict[str, Any]:
    """Sort the entries of a ``contents`` or ``essential`` map.

    chisel-releases requires both to be sorted bytewise. Python compares strings
    by code point, which gives the same order as comparing their UTF-8 bytes.
    """
    return {
        key: _InlineMap(value) if isinstance(value, dict) else value
        for key, value in sorted(entries.items())
    }


class Slice(CraftBaseModel):
    """Definition of a single chisel slice.

    Note that this is not a comprehensive model. It only has keys used by Bincraft.
    """

    essential: dict[str, Any] = pydantic.Field(default_factory=dict)
    """The slices this slice needs, mapped to their options (usually none)."""

    contents: dict[str, Any] = pydantic.Field(default_factory=dict)

    @override
    def marshal(self) -> dict[str, str | list[str] | dict[str, Any]]:
        """Convert to a dictionary, without an empty ``essential``."""
        data = super().marshal()
        if not data.get("essential"):
            data.pop("essential", None)
        return data


class PackageSlicesFile(CraftBaseModel):
    """Chisel package slices file.

    Note that this is not a comprehensive model. It only has keys used by Bincraft.

    Source: https://github.com/canonical/chisel/blob/4cad4107c78a3f78695a7e4f8b698144e61dea73/internal/setup/yaml.go
    """

    package: str

    store: str | None = None
    """The store that provides the package. Bincraft does not set it."""

    default_track: str | None = None
    """The track used when a reference names none. Bincraft does not set it."""

    essential: dict[str, Any] = pydantic.Field(default_factory=dict)
    """The slices that every slice of the package needs."""

    slices: dict[str, Slice] = pydantic.Field(default_factory=dict)

    @pydantic.model_validator(mode="after")
    def _validate_store_and_track(self) -> Self:
        """Chisel accepts ``store`` and ``default-track`` only together."""
        if (self.store is None) != (self.default_track is None):
            raise ValueError("'store' and 'default-track' must be set together")
        return self

    @override
    def marshal(self) -> dict[str, str | list[str] | dict[str, Any]]:
        """Convert to a dictionary, without unset keys or an empty ``essential``."""
        data = super().marshal()
        for key in ("store", "default-track", "essential"):
            if not data.get(key):
                data.pop(key, None)
        if "slices" in data:
            data["slices"] = {
                name: slice_.marshal() for name, slice_ in self.slices.items()
            }
        return data

    @override
    def to_yaml_string(self) -> str:
        """Format the package slices file as a Chisel-compatible YAML string.

        Adds comments on how to finalize the package slices file.
        """
        data = cast("dict[str, Any]", self.marshal())

        for section in (data, *data.get("slices", {}).values()):
            for key in ("essential", "contents"):
                if key in section:
                    section[key] = _sorted_entries(section[key])

        yaml_content = yaml.dump(
            data,
            Dumper=_SliceYamlDumper,
            sort_keys=False,
            # Keep an inline map on the line of its key, however long the path is.
            width=float("inf"),
        )

        return f"{_PACKAGE_SLICES_FILE_HEADER}{yaml_content}"

    @override
    def to_yaml_file(self, path: pathlib.Path) -> None:
        """Write the package slices file to a YAML file."""
        path.write_text(self.to_yaml_string())
