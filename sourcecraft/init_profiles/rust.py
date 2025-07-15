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
"""Functions for the "rust" init profile."""

import json
import os
import pathlib
import subprocess
from collections.abc import Iterator
from dataclasses import dataclass
from typing import Any, cast

import craft_cli
import yaml
from craft_application.util import dump_yaml


def get_rust_project_parts(name: str, project_dir: pathlib.Path) -> str:
    """Generate the YAML for the parts for the project at ``project_dir`` and its dependencies."""
    # The generation happens in sequential steps:
    # First, use cargo to collect package metadata
    metadata = _get_metadata(project_dir)

    # Next, strip down this metadata into a lightweight model with the data we need.
    packages = _get_packages(metadata)

    # Convert this model into a set of parts.
    parts = _get_parts(packages)

    dependencies = list(parts.keys())

    # add main part
    parts[name] = {
        "source": ".",
        "plugin": "rust",
        "build-packages": ["cargo", "rustc"],
        "build-environment": [{"CARGO_NET_OFFLINE": "true"}],
        "after": dependencies,
    }

    # Finally, dump the parts to yaml.
    try:
        part_str = dump_yaml({"parts": parts})
    except yaml.YAMLError as err:
        raise craft_cli.errors.CraftError(
            message=f"Failed to generate parts definition for {name!r}.",
        ) from err

    return part_str


@dataclass
class RustPackage:
    """Data about a Rust package."""

    name: str
    version: str
    source_url: str


def _run(cmd: list[str], cwd: pathlib.Path) -> str:
    """Run a command with subprocess and return the output.

    :param cmd: The command to run.
    :param cwd: The working directory to run the command in.

    :returns: The output of the command.
    """
    craft_cli.emit.debug(f"Running command: {' '.join(cmd)!r}")
    env = os.environ.copy()
    path = env.get("PATH")

    home = env.get("HOME", "")
    cargo_home = env.get("CARGO_HOME", f"{home}/.cargo")
    new_path = str(pathlib.Path(f"{cargo_home}/bin").expanduser())

    path = f"{path}:{new_path}" if path else new_path
    env["PATH"] = path

    craft_cli.emit.debug(f"Adding {new_path!r} to PATH.")
    result = subprocess.run(
        cmd, cwd=cwd, capture_output=True, text=True, check=True, env=env
    )
    return result.stdout


def _get_metadata(target: pathlib.Path) -> dict[str, Any]:
    """Get the metadata for the packages that are required to build ``target``."""
    craft_cli.emit.progress("Retrieving dependencies data from crates.io")
    try:
        command = ["cargo", "metadata", "--format-version", "1"]
        if (target / "Cargo.lock").is_file():
            # Ensure the lockfile is used
            command.append("--locked")
        metadata = _run(command, target)
    except OSError as err:
        raise craft_cli.CraftError(
            "cargo is not installed",
            resolution="Install 'cargo' before proceeding",
        ) from err
    except subprocess.CalledProcessError as err:
        craft_cli.emit.debug(f"Metadata collect failure stdout: {err.stdout}")
        craft_cli.emit.debug(f"Metadata collect failure stderr: {err.stderr}")
        raise craft_cli.CraftError("Cannot collect metadata for the project") from err
    try:
        return cast(dict[str, Any], json.loads(metadata))
    except json.JSONDecodeError as err:
        raise craft_cli.CraftError("Cannot parse metadata for the project") from err


def _get_packages(metadata: dict[str, Any]) -> Iterator[RustPackage]:
    """Create iterator over all dependencies."""
    unparsed_packages = metadata.get("packages", [])

    craft_cli.emit.progress("Parsing Rust package dependencies")

    # parse cargo metadata output according to
    # https://doc.rust-lang.org/cargo/commands/cargo-metadata.html
    for package in unparsed_packages:
        pkg_name = package["name"]
        source = package.get("source")

        # skip local packages - the one with `source` set to null
        if source is None:
            craft_cli.emit.debug(f"Skipping {pkg_name!r} as this is local dependency.")
            continue

        yield RustPackage(
            name=pkg_name,
            source_url=package.get("repository") or source,
            version=package.get("version", "0.0.0"),
        )


def _get_parts(packages: Iterator[RustPackage]) -> dict[str, Any]:
    """Create the parts spec for all dependencies."""
    return {rust_package.name: _build_part(rust_package) for rust_package in packages}


def _build_part(package: RustPackage) -> dict[str, Any]:
    """Create a part spec for a single rust dependency."""
    return {
        "source": package.source_url,
        "source-type": "git",
        "source-tag": package.version,
        "source-depth": 1,
        "plugin": "cargo-use",
    }
