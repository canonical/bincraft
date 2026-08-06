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
"""Functions for the "dart" init profile."""

from __future__ import annotations

import datetime
import pathlib
from typing import Any, cast

import craft_cli
import yaml
from craft_application.util import dump_yaml


def get_pubspec_bincraft_version(version: str, project_dir: pathlib.Path) -> str:
    """Get the version to render for a pubspec-based project."""
    pubspec = project_dir / "pubspec.yaml"
    if pubspec.is_file():
        pubspec_version = _load_pubspec(pubspec).get("version")
        if isinstance(pubspec_version, str) and pubspec_version:
            return pubspec_version
        return version

    return datetime.date.today().strftime("%Y%m%d")


def get_pubspec_project_name(name: str, project_dir: pathlib.Path) -> str:
    """Get the name to render for a pubspec-based project."""
    if (project_dir / "pubspec.yaml").is_file():
        return _get_pubspec_name(project_dir)

    return name


def get_pubspec_project_parts(
    project_dir: pathlib.Path,
    plugin_name: str,
) -> str:
    """Generate YAML parts for projects that are described by ``pubspec.yaml``."""
    pubspec_dirs = _find_pubspec_dirs(project_dir)
    parts: dict[str, Any] = _get_parts(
        project_dir, pubspec_dirs, plugin_name=plugin_name
    )

    try:
        part_str = dump_yaml(parts)
    except yaml.YAMLError as err:
        raise craft_cli.errors.CraftError(
            message=f"Failed to process pubspec for {str(project_dir)!r}.",
        ) from err

    return part_str


def _find_pubspec_dirs(project_dir: pathlib.Path) -> list[pathlib.Path]:
    """Find directories containing a ``pubspec.yaml`` file within ``project_dir``."""
    pubspec_dirs = sorted(
        (
            pubspec.parent
            for pubspec in project_dir.rglob("pubspec.yaml")
            if pubspec.is_file()
        ),
        key=lambda path: (len(path.relative_to(project_dir).parts), str(path)),
    )

    filtered_pubspec_dirs: list[pathlib.Path] = []
    for pubspec_dir in pubspec_dirs:
        # Keep only package roots. If a parent package has already been discovered,
        # ignore nested packages under it.
        if any(parent in filtered_pubspec_dirs for parent in pubspec_dir.parents):
            continue
        filtered_pubspec_dirs.append(pubspec_dir)

    if not filtered_pubspec_dirs:
        raise craft_cli.errors.CraftError(
            message=(
                f"Could not find a 'pubspec.yaml' file within the project directory "
                f"{str(project_dir)!r}"
            ),
            resolution="Change to the directory containing the Dart sources or use '--project-dir'",
        )

    craft_cli.emit.debug(f"Found {len(filtered_pubspec_dirs)} pubspec.yaml file(s).")
    return filtered_pubspec_dirs


def _get_pubspec_name(pubspec_dir: pathlib.Path) -> str:
    """Get the package name declared in a ``pubspec.yaml`` file."""
    pubspec = pubspec_dir / "pubspec.yaml"
    data = _load_pubspec(pubspec)

    package_name: Any = data.get("name")
    if not isinstance(package_name, str) or not package_name:
        raise craft_cli.errors.CraftError(
            message=f"Could not determine the package name from {str(pubspec)!r}.",
            resolution="Add a 'name' field to the pubspec.yaml file.",
        )

    return package_name


def _load_pubspec(pubspec: pathlib.Path) -> dict[str, Any]:
    """Load a Dart package manifest."""
    try:
        data: Any = yaml.safe_load(pubspec.read_text()) or {}
    except yaml.YAMLError as err:
        raise craft_cli.errors.CraftError(
            message=f"Failed to parse {str(pubspec)!r}.",
            resolution="Ensure the pubspec.yaml file is valid YAML.",
        ) from err

    if not isinstance(data, dict):
        raise craft_cli.errors.CraftError(
            message=f"Failed to parse {str(pubspec)!r}.",
            resolution="Ensure the pubspec.yaml file is valid YAML.",
        )

    return cast(dict[str, Any], data)


def _get_parts(
    project_dir: pathlib.Path,
    pubspec_dirs: list[pathlib.Path],
    plugin_name: str,
) -> dict[str, Any]:
    """Create parts for all local Dart packages found under ``project_dir``."""
    parts: dict[str, Any] = {}

    for pubspec_dir in pubspec_dirs:
        part_name = _get_pubspec_name(pubspec_dir)
        part: dict[str, Any] = {
            "plugin": plugin_name,
            "source": ".",
            "after": [plugin_name],
        }
        subdir = pubspec_dir.relative_to(project_dir)
        if subdir != pathlib.Path():
            part["source-subdir"] = str(subdir)
        parts[part_name] = part

    return parts
