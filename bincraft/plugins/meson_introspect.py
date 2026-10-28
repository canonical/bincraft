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
"""Introspection of Meson projects."""

from __future__ import annotations

import dataclasses
import json
import pathlib
import subprocess
from typing import Any

from craft_cli import CraftError


@dataclasses.dataclass(frozen=True)
class MesonDependency:
    """A dependency declared in a meson.build file.

    :param required: None when it depends on a value only known at configure
        time, such as a feature option.
    """

    name: str
    required: bool | None = True
    version: tuple[str, ...] = ()
    has_fallback: bool = False
    conditional: bool = False


@dataclasses.dataclass(frozen=True)
class MesonOption:
    """A build option declared by a Meson project."""

    name: str
    type: str
    value: Any
    section: str
    description: str = ""
    choices: tuple[str, ...] = ()


@dataclasses.dataclass(frozen=True)
class MesonProjectInfo:
    """Static information about a Meson project."""

    name: str
    version: str
    license: tuple[str, ...]
    subprojects: tuple[str, ...]


@dataclasses.dataclass(frozen=True)
class MesonIntrospection:
    """The result of introspecting a Meson project."""

    project: MesonProjectInfo
    dependencies: tuple[MesonDependency, ...]
    options: tuple[MesonOption, ...]

    @property
    def user_options(self) -> tuple[MesonOption, ...]:
        """Return only the options defined by the project itself."""
        return tuple(o for o in self.options if o.section == "user")


def introspect_source(project_dir: pathlib.Path) -> MesonIntrospection:
    """Introspect a Meson project from its sources, without configuring it.

    :param project_dir: The directory containing the top-level meson.build.

    :raises CraftError: If meson fails or returns unexpected output.
    """
    data = _run_introspect(
        project_dir / "meson.build", "--projectinfo", "--dependencies", "--buildoptions"
    )
    return _parse(data)


def _run_introspect(target: pathlib.Path, *flags: str) -> dict[str, Any]:
    try:
        result = subprocess.run(
            ["meson", "introspect", str(target), *flags],
            capture_output=True,
            text=True,
            check=True,
        )
    except FileNotFoundError as err:
        raise CraftError("Cannot introspect: 'meson' is not installed.") from err
    except subprocess.CalledProcessError as err:
        raise CraftError(
            f"meson introspect failed for {str(target)!r}.",
            details=(err.stderr or err.stdout or "").strip(),
        ) from err

    try:
        data = json.loads(result.stdout)
    except json.JSONDecodeError as err:
        raise CraftError("meson introspect returned invalid JSON.") from err
    if not isinstance(data, dict):
        raise CraftError("meson introspect returned unexpected output.")
    return data


def _parse_required(value: object) -> bool | None:
    return value if isinstance(value, bool) else None


def _parse(data: dict[str, Any]) -> MesonIntrospection:
    info = data.get("projectinfo", {})
    return MesonIntrospection(
        project=MesonProjectInfo(
            name=info.get("descriptive_name", ""),
            version=info.get("version", "undefined"),
            license=tuple(info.get("license", ())),
            subprojects=tuple(s["name"] for s in info.get("subprojects", ())),
        ),
        dependencies=tuple(
            MesonDependency(
                name=d["name"],
                required=_parse_required(d.get("required", True)),
                version=tuple(d.get("version", ())),
                has_fallback=d.get("has_fallback", False),
                conditional=d.get("conditional", False),
            )
            for d in data.get("dependencies", ())
        ),
        options=tuple(
            MesonOption(
                name=o["name"],
                type=o["type"],
                value=o["value"],
                section=o["section"],
                description=o.get("description", ""),
                choices=tuple(o.get("choices", ())),
            )
            for o in data.get("buildoptions", ())
        ),
    )
