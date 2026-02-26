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
"""Functions for the "ruby" init profile."""

import json
import pathlib
import subprocess
from typing import Any, cast

import craft_cli
import yaml
from craft_application.util import dump_yaml

# Packages reported as dependencies that can be safely omitted
SKIP_GEM_DEPENDENCIES = ["bundler"]


def get_ruby_project_parts(name: str, project_dir: pathlib.Path) -> str:
    """Generate the YAML for the parts for the project at ``project_dir`` and its dependencies."""
    # Convert the JSON output of our resolver tool into a parts dict.
    parts_dict: dict[str, dict[str, Any]] = {}
    gem_info = get_gem_info(project_dir)
    for g in gem_info:
        if g["name"] in SKIP_GEM_DEPENDENCIES:
            continue

        parts_dict[g["name"]] = {
            "plugin": "ruby",
            "source": g["source_url"],
            "source-type": "git",
            "source-tag": "v" + g["version"],
            "source-depth": 1,
            "build-attributes": ["self-contained"],
        }
        if g["dependencies"]:
            parts_dict[g["name"]]["after"] = g["dependencies"]

    # Construct final part with direct dependencies
    parts_dict[name] = {
        "plugin": "ruby",
        "source": ".",
        "ruby-use-bundler": "true",
        "build-packages": ["ruby", "ruby-bundler"],
        "build-attributes": ["self-contained"],
        "after": [
            g["name"]
            for g in gem_info
            if g["is_direct"] and g["name"] not in (name, *SKIP_GEM_DEPENDENCIES)
        ],
    }

    # Finally, dump the parts to yaml.
    try:
        part_str = dump_yaml({"parts": parts_dict})
    except yaml.YAMLError as err:
        raise craft_cli.errors.CraftError(
            message="Failed to process the Gemfile sources.",
        ) from err

    return part_str


def _run(cmd: list[str], cwd: pathlib.Path) -> str:
    """Run a command with subprocess and return the output.

    :param cmd: The command to run.
    :param cwd: The working directory to run the command in.

    :returns: The output of the command.
    """
    craft_cli.emit.debug(f"Running command: {' '.join(cmd)!r}")
    result = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, check=True)
    return result.stdout


def get_gem_info(project_dir: pathlib.Path) -> list[dict[str, Any]]:
    """Get gem info for a Ruby project using the API exposed by Bundler.

    :param project_dir: The project directory.

    :raises CraftError: If ruby or bundler are not installed.
    :raises CraftError: If the project doesn't have a Gemfile or Gemfile.lock file.
    :raises CraftError: If the 'ruby' command fails.

    :returns: A list of Ruby gems.
    """
    # Ensure both Ruby and Bundler are installed
    for tool in ("ruby", "bundler"):
        try:
            tool_version = _run([tool, "--version"], project_dir)
        except (subprocess.CalledProcessError, OSError) as err:
            raise craft_cli.errors.CraftError(
                message=f"Couldn't initialize Ruby project because {tool} executable couldn't be found or executed.",
                resolution=f"Install {tool} and try again.",
            ) from err
        craft_cli.emit.debug(f"Using {tool_version.strip()}")

    # Either Gemfile or lockfile must exist to perform dependency resolution
    if not any(
        (project_dir / project_file).exists()
        for project_file in ("Gemfile", "gems.rb", "Gemfile.lock", "gems.locked")
    ):
        raise craft_cli.errors.CraftError(
            message=f"Could not find a Gemfile or lockfile in the project directory {str(project_dir)!r}",
            resolution="Change to the directory containing the Gemfile or use '--project-dir'",
        )

    # Use Ruby's own libraries to perform the metadata lookup and dependency resolution
    init_profile_dir = pathlib.Path(__file__).parent
    resolver_script = init_profile_dir / "ruby" / "gemfile_resolver.rb"
    try:
        resolver_output_json = _run(["ruby", str(resolver_script)], project_dir)
    except subprocess.CalledProcessError as err:
        raise craft_cli.errors.CraftError(
            message="Failed to resolve dependencies for the project.",
            details=f"{' '.join(err.cmd)!r} failed with error:\n{err.stderr}",
            resolution="Ensure the Gemfile is valid.",
        ) from err

    # Parse the output of our custom Ruby script
    try:
        gem_info = cast(list[dict[str, Any]], json.loads(resolver_output_json))
    except json.JSONDecodeError as err:
        raise craft_cli.errors.CraftError(
            message="Failed to parse gem info for the project.",
            resolution="Ensure the Gemfile is valid.",
        ) from err

    craft_cli.emit.debug(f"Found {len(gem_info)} gems.")
    return gem_info
