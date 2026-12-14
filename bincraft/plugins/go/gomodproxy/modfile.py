# -*- Mode:Python; indent-tabs-mode:nil; tab-width:4 -*-
#
# Copyright 2026 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU General Public License version 3 as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License
# along with this program.  If not, see <http://www.gnu.org/licenses/>.

"""Parsing ``go.mod`` through the Go toolchain's own JSON export."""

from __future__ import annotations

import json
import subprocess
from dataclasses import dataclass
from typing import TYPE_CHECKING, Any, cast

if TYPE_CHECKING:
    from pathlib import Path


@dataclass(frozen=True, slots=True)
class Requirement:
    """One entry from a ``go.mod`` ``require`` block."""

    path: str
    version: str


@dataclass(frozen=True, slots=True)
class ModFile:
    """The subset of ``go mod edit -json`` output that this package needs."""

    module_path: str
    requires: tuple[Requirement, ...]


def read_mod_file(path: str | Path) -> ModFile:
    """Parse a ``go.mod`` using the toolchain's own parser."""
    try:
        result = subprocess.run(
            ["go", "mod", "edit", "-json", str(path)],
            stdout=subprocess.PIPE,
            text=True,
            check=True,
        )
    except (OSError, subprocess.CalledProcessError) as exc:
        raise OSError(f"reading {path}: {exc}") from exc

    try:
        data = cast("dict[str, Any]", json.loads(result.stdout))
    except json.JSONDecodeError as exc:
        raise ValueError(f"parsing {path}: {exc}") from exc

    module = cast("dict[str, Any]", data.get("Module") or {})
    module_path = str(module.get("Path", ""))
    requires_data = cast("list[dict[str, Any]]", data.get("Require") or [])
    requires = tuple(
        Requirement(path=r["Path"], version=r["Version"]) for r in requires_data
    )
    return ModFile(module_path=module_path, requires=requires)
