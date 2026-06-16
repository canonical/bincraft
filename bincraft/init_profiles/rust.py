#  This file is part of bincraft.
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
from dataclasses import dataclass
from typing import Any, Literal

import craft_cli
import yaml
from craft_application.util import dump_yaml
from pydantic import BaseModel


def get_rust_project_parts(name: str, project_dir: pathlib.Path) -> str:
    """Generate the YAML for the parts for the project at ``project_dir`` and its dependencies."""
    # The generation happens in sequential steps:
    # First, use cargo to collect package metadata
    metadata = _get_metadata(project_dir)

    # Prepare the list of parts
    parts = _get_parts(metadata)

    # Prepare the list of slices
    slices = _get_slices(metadata)

    # Finally, dump the parts to yaml.
    try:
        part_str = dump_yaml({"parts": parts, "slices": slices})
    except yaml.YAMLError as err:
        raise craft_cli.errors.CraftError(
            message=f"Failed to generate parts definition for {name!r}.",
        ) from err

    return part_str


# https://doc.rust-lang.org/cargo/reference/cargo-targets.html#the-crate-type-field
RustCrateKind = Literal[
    "bin", "lib", "rlib", "dylib", "cdylib", "staticlib", "proc-macro"
]


@dataclass
class CargoWorkspacePackageDependency(BaseModel):
    """https://doc.rust-lang.org/cargo/commands/cargo-metadata.html `.packages.*.dependencies.*`."""

    name: str
    req: str
    kind: Literal["dev", "build"] | None = None
    optional: bool
    uses_default_features: bool
    features: list[str]
    target: str | None = None
    path: str | None = None


@dataclass
class CargoWorkspacePackageTargets(BaseModel):
    """https://doc.rust-lang.org/cargo/commands/cargo-metadata.html `.packages.*.targets.*`."""

    kind: list[
        RustCrateKind | Literal["bin", "example", "test", "bench", "custom-build"]
    ]
    crate_types: list[RustCrateKind]
    name: str
    required_features: list[str] | None = None


@dataclass
class CargoWorkspacePackage(BaseModel):
    """https://doc.rust-lang.org/cargo/commands/cargo-metadata.html `.packages.*`."""

    name: str
    version: str
    id: str
    license: str | None = None
    license_file: str | None = None
    dependencies: list[CargoWorkspacePackageDependency]
    targets: list[CargoWorkspacePackageTargets]
    features: dict[str, list[str]]
    manifest_path: str
    readme: str | None = None
    links: str | None = None


@dataclass
class CargoMetadata(BaseModel):
    """https://doc.rust-lang.org/cargo/commands/cargo-metadata.html."""

    packages: list[CargoWorkspacePackage]
    workspace_members: list[str]
    workspace_default_members: list[str]
    target_directory: str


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


def _get_metadata(target: pathlib.Path) -> CargoMetadata:
    """Get the metadata for the Cargo packages at ``target``."""
    craft_cli.emit.progress("Reading Cargo metadata for the workspace")
    try:
        manifest_path = target / "Cargo.toml"
        command = [
            "cargo",
            "metadata",
            f"--manifest-path={manifest_path}",
            "--format-version=1",
            "--no-deps",
            "--frozen",
        ]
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
        return CargoMetadata.model_validate_json(metadata)
    except json.JSONDecodeError as err:
        raise craft_cli.CraftError("Cannot parse metadata for the project") from err


def _packages_to_package(metadata: CargoMetadata) -> list[CargoWorkspacePackage]:
    """Package workspace default members and their workspace member dependencies."""
    craft_cli.emit.progress("Selecting which packages to package as bins")

    to_package: list[CargoWorkspacePackage] = []
    scanned: list[str] = []
    needs_scan = metadata.workspace_default_members.copy()
    while needs_scan:
        package_id = needs_scan.pop()
        scanned.append(package_id)

        try:
            package = next(pkg for pkg in metadata.packages if pkg.id == package_id)
            to_package.append(package)
            for dep in package.dependencies:
                # A path dependency means that it's local.
                if dep.path is None:
                    continue
                package_id = dep.name
                package = next(
                    pkg for pkg in metadata.packages if pkg.name == package_id
                )
                package_id = package.id
                if package_id not in scanned and package_id not in needs_scan:
                    needs_scan.append(package_id)
        except StopIteration:
            raise craft_cli.CraftError(f"Package {package_id!r} unexpectedly not found")

    return to_package


def _get_parts(metadata: CargoMetadata) -> dict[str, Any]:
    """Create the parts spec for all packages."""
    craft_cli.emit.progress("Generating parts for Cargo packages")

    parts: dict[str, Any] = {}
    for package in _packages_to_package(metadata):
        sd_name = _map_cargo_package_to_sd(package.name, None)
        parts[sd_name] = _build_part(package)

    return parts


MAX_NAME_LENGTH = 35


def _map_cargo_package_to_sd(name: str, chisel: str | None = None) -> str:
    """Map a Cargo package name to its corresponding bincraft package name."""
    name = name.replace("_", "-")

    if len(name) > MAX_NAME_LENGTH:
        raise craft_cli.CraftError(
            f"`rust-{name}` exceeds the SuperDistro package name length limit of 40 characters and will need a shortname mapping assigned."
        )

    # FUTURE: This mapping is incorrect if we package multiple crates in one SD package
    if chisel is not None:
        return f"bin-rust-{name}_{chisel}"
    return f"rust-{name}"


def _build_part(package: CargoWorkspacePackage) -> dict[str, Any]:
    """Create a part spec for a single Cargo package."""
    build_slices: list[str] = []
    for dep in package.dependencies:
        if dep.path is not None:
            continue
        chisel = _map_cargo_package_to_sd(dep.name, "dev")
        build_slices.append(chisel)
        build_slices.extend(f"{chisel}-{feature}" for feature in dep.features)

    if package.links is not None:
        build_slices.append(f"bin-{package.links}_lib")

    return {
        "source": ".",
        "plugin": "rust",
        "rust-path": package.manifest_path,
        "build-slices": build_slices,
    }


def _get_slices(metadata: CargoMetadata) -> dict[str, Any]:
    """Create the slices spec for all packages."""
    craft_cli.emit.progress("Generating slices for Cargo packages")

    primary = None
    if len(metadata.workspace_default_members) == 1:
        primary = metadata.workspace_default_members[0]

    slices: dict[str, Any] = {}
    for package in _packages_to_package(metadata):
        slices.update(_build_slice(package, is_primary=(package.id == primary)))

    return slices


def _build_slice(package: CargoWorkspacePackage, *, is_primary: bool) -> dict[str, Any]:
    """Create a slice spec for a Cargo package."""
    sd_name = _map_cargo_package_to_sd(package.name)
    prefix = f"{sd_name}-" if not is_primary else ""

    slices: dict[str, Any] = {
        f"{prefix}dev": _build_dev_slice(package),
        f"{prefix}lib": _build_lib_slice(package),
    }

    for feature in package.features:
        # should add feature-enabled optional dependencies
        slices[f"{prefix}lib-{feature}"] = {"essential": [f"bin-{sd_name}_{prefix}lib"]}

    for target in [tgt for tgt in package.targets if "bin" in tgt.kind]:
        slices[f"bin-{prefix}"].kind = {"essential": f"bin-{sd_name}_{prefix}lib"}
        if target.required_features is not None:
            slices[f"bin-{prefix}"]["essential"].extend(
                [
                    f"bin-{sd_name}_{prefix}lib-{feature}"
                    for feature in target.required_features
                ]
            )

    return slices


def _build_dev_slice(package: CargoWorkspacePackage) -> dict[str, Any]:
    """Create the _dev slice spec for a Cargo package."""
    crate_dir = f"/usr/share/cargo/registry/{package.name}-*"
    # assume conventional paths
    chisel = {
        "contents": [
            f"{crate_dir}/Cargo.toml",
            f"{crate_dir}/README*",
            f"{crate_dir}/build.rs",
            f"{crate_dir}/src",
            f"{crate_dir}/bin",
        ]
    }

    if package.dependencies:
        chisel.update(
            {
                "essential": [
                    _map_cargo_package_to_sd(pkg.name, "dev")
                    for pkg in package.dependencies
                ]
            }
        )

    return chisel


def _build_lib_slice(package: CargoWorkspacePackage) -> dict[str, Any]:
    """Create the _lib slice spec for a Cargo package."""
    chisel = {
        "essential": [
            _map_cargo_package_to_sd(pkg.name, "lib")
            for pkg in package.dependencies
            if pkg.kind != "dev"
        ]
    }
    if package.links is not None:
        # should only add if default feature set includes the dependency
        chisel["essential"].append(f"bin-{package.links}_lib")

    return chisel
