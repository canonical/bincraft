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
"""Functions for the "go" init profile."""

from __future__ import annotations

import dataclasses
import itertools
import json
import re
import subprocess
from typing import TYPE_CHECKING, Any
from urllib import parse

import craft_cli
import yaml
from craft_application.util import dump_yaml

if TYPE_CHECKING:
    import pathlib

# regex for Go package versions, such as:
# v0.0.0-20190502131153-809d4375e1fb
# v0.21.1-0.20240508182429-e35e4ccd0d2d
COMMIT_RE = re.compile(r"v\d+\.\d+\.\d+-(?:\d+\.)?\d{14}-(?P<hash>[a-f0-9]+)")


def get_go_project_parts(name: str, project_dir: pathlib.Path) -> str:
    """Parse a go.mod file and return a parts entry for it and its packages.

    :param name: The project name.
    :param project_dir: The project directory.

    :raises CraftError: If the Go packages couldn't be parsed.

    :returns: A parts definition for the Go project, formatted as a multi-line yaml string.
    """
    craft_cli.emit.progress("Parsing 'go.mod' file.")
    go_packages = _get_packages(project_dir)
    parts = _create_parts(go_packages, name)

    parts_stringified = ["parts:"]

    for part in parts:
        part_name, part_definition = part.part_definition.popitem()
        if origin_url := part.origin_url:
            parts_stringified.append(f"  # {origin_url}")
        part_prefix = "  " if part.parsed else "  # "

        try:
            part_str = dump_yaml({part_name: part_definition})
        except yaml.YAMLError as err:
            raise craft_cli.errors.CraftError(
                message="Failed to parse 'go.mod' file.",
            ) from err
        else:
            parts_stringified.extend(
                f"{part_prefix}{part_definition_line}"
                for part_definition_line in part_str.splitlines()
            )

        parts_stringified.append("")

    return "\n".join(parts_stringified)


def _run(cmd: list[str], cwd: pathlib.Path) -> str:
    """Run a command with subprocess and return the output.

    :param cmd: The command to run.
    :param cwd: The working directory to run the command in.

    :returns: The output of the command.
    """
    craft_cli.emit.debug(f"Running command: {' '.join(cmd)!r}")
    result = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, check=True)
    return result.stdout


def _get_packages(project_dir: pathlib.Path) -> list[dict[str, Any]]:
    """Get packages for a Go project doing a 'go mod edit -json'.

    :param project_dir: The project directory.

    :raises CraftError: If go is not installed.
    :raises CraftError: If the project doesn't have a 'go.mod' file.
    :raises CraftError: If the 'go' command fails.

    :returns: A list of Go packages.
    """
    # ensure Go is installed
    try:
        version = _run(["go", "version"], project_dir)
    # 'go' is provided by the user, so be thorough with error handling
    except (subprocess.CalledProcessError, OSError) as err:
        raise craft_cli.errors.CraftError(
            message="Couldn't initialize Go project because 'go' executable couldn't be found or executed.",
            resolution="Install 'go' and try again.",
        ) from err
    craft_cli.emit.debug(f"Using go: {version.strip()}")

    # this check isn't necessary because the 'go' command below will fail anyways.
    # However, being in the wrong directory may be a common mistake, so give a friendly error.
    if not (project_dir / "go.mod").exists():
        raise craft_cli.errors.CraftError(
            message=f"Could not find a 'go.mod' file in the project directory {str(project_dir)!r}",
            resolution="Change to the directory containing the Go project or use '--project-dir'",
        )

    try:
        package_data = _run(["go", "mod", "edit", "-json"], project_dir)
    except subprocess.CalledProcessError as err:
        raise craft_cli.errors.CraftError(
            message="Failed to get package data for the project.",
            details=f"{' '.join(err.cmd)!r} failed with error:\n{err.stderr}",
            resolution="Ensure the Go project is valid.",
        ) from err

    try:
        mod_info = json.loads(package_data)
    except json.JSONDecodeError as err:
        raise craft_cli.errors.CraftError(
            message="Failed to parse package data for the project.",
            resolution="Ensure the Go project is valid.",
        ) from err

    packages: list[dict[str, Any]] = mod_info.get("Require") or []
    craft_cli.emit.debug(f"Found {len(packages)} packages.")
    return packages


@dataclasses.dataclass
class _GoPart:
    """Part that represents entry in parts dict."""

    origin_url: str
    origin_version: str
    part_definition: dict[str, Any]
    parsed: bool = False


def _create_parts(go_packages: list[dict[str, Any]], name: str) -> list[_GoPart]:
    """Parse a list of Go packages and create a list of parts for dependencies.

    :param go_packages: A list of Go packages data.
    :param name: The project name, used as the final part name.

    :returns: A dictionary of parts data for all Go packages.
    """
    parts: list[_GoPart] = []

    for package in go_packages:
        url = package.get("Path")
        version = package.get("Version")
        if not url or not version:
            # this is unexpected - packages should always URL and version
            craft_cli.emit.progress(
                f"Skipping package without a URL and version: {package!r}",
                permanent=True,
            )
            continue

        # Mark top-level domains like 'go.starlark.net' as not parsed.
        # The presence of a slash ("/") in the rewritten namespace indicates that the package
        # is part of a deeper hierarchy and can be parsed. Top-level domains lack a slash
        # and are considered unparsable.
        unparsable_part = "/" not in rewrite_namespace(url)
        parts.append(
            _GoPart(
                origin_url=url,
                origin_version=version,
                part_definition=_create_part(url, version),
                parsed=not unparsable_part,
            )
        )

    unhandled_deps = [
        f"{part.origin_url} {part.origin_version}" for part in parts if not part.parsed
    ]
    if unhandled_deps:
        unhandled_yaml = yaml.dump(unhandled_deps)
        craft_cli.emit.progress(
            f"The following modules couldn't be parsed and were ignored:\n{unhandled_yaml}",
            permanent=True,
        )

    parts.append(
        _GoPart(
            origin_url="",
            origin_version="",
            part_definition={name: _create_final_part(parts)},
            parsed=True,
        )
    )

    return parts


def _create_part(url: str, version: str) -> dict[str, Any]:
    """Create a part for a Go dependency.

    :param url: The URL of the package.
    :param version: The version of the package.

    :returns: A part definition for the Go package.
    """
    craft_cli.emit.debug(f"Processing package: {url} {version}")
    part = {"plugin": "go-use", "source-type": "git"}

    part_name = _formulate_part_name(url)
    url = rewrite_namespace(url)

    if url.startswith("golang.org/x"):
        # get '<package>' from 'golang.org/x/<package>'
        mod_name = url.rsplit("/", maxsplit=1)[-1]
        part["source"] = f"https://go.googlesource.com/{mod_name}"
    elif url.startswith("gopkg.in"):
        # get '<package>' from 'github.com'
        _, *package_details = url.split("/")
        maximum_go_pkg_elements = 2
        if len(package_details) > maximum_go_pkg_elements or len(package_details) == 0:
            raise craft_cli.errors.CraftError(
                message=f"Incorrect gopkg.in definition for {url!r}",
            )

        pkg_name, *_ = package_details[-1].rsplit(".", maxsplit=1)
        domain = (
            package_details[0]
            if len(package_details) == maximum_go_pkg_elements
            else f"go-{pkg_name}"
        )

        part["source"] = f"https://github.com/{domain}/{pkg_name}"
    else:
        part["source"] = f"https://{url}"

    if m := COMMIT_RE.match(version):
        git_hash = m.group("hash")
        part["source-commit"] = git_hash
    else:
        part["source-tag"] = version

    rewrite_subdir(part)

    return {part_name: part}


URL_MAPS = {
    # General namespace rewrites
    "rsc.io/": "github.com/rsc/",
    "cloud.google.com/go/": "github.com/googleapis/google-cloud-go/",
    "go.etcd.io/": "github.com/etcd-io/",
    # Known single-package exceptions
    "go.starlark.net": "github.com/google/starlark-go",
    "cel.dev/expr": "github.com/google/cel-spec",
}


def rewrite_namespace(url: str) -> str:
    """Rewrite known forwarding URLs to their canonical forms.

    A lot of go packages are on their own namespaces that don't actually host the git
    repositories. This rewrites the values for common ones.
    """
    for alias, source in URL_MAPS.items():
        if url.startswith(alias):
            return f"{source}{url.removeprefix(alias)}"
    return url


def rewrite_subdir(part: dict[str, str]) -> None:
    """Rewrite a git repository if we're clearly in a subdirectory."""
    source_url = parse.urlparse(part["source"])
    match source_url.hostname:
        case "github.com":
            # The path will look like "/canonical/bincraft/some/other/dir"
            if source_url.path.count("/") > 2:  # noqa: PLR2004
                _, owner, repo, subdir = source_url.path.split("/", maxsplit=3)
                source_url = source_url._replace(path=f"{owner}/{repo}")
                part["source-subdir"] = subdir
                part["source"] = source_url.geturl()
        case _:
            pass


def _formulate_part_name(url: str) -> str:
    """Convert a URL into a part name.

    The format is `go-<domain>-<path>` where the top-level domain is removed,
    slashes are replaced with hyphens, and the part name is lowercased.

    :param url: The URL of the package.

    :returns: A part name for the Go package.
    """
    # go deps don't have a scheme, so add one to parse the URL
    parsed_url = parse.urlparse(f"https://{url}")

    # remove top-level domain (like .com, .org)
    domain_name = parsed_url.netloc.rsplit(".", maxsplit=1)[0]
    domain_name = domain_name.replace(".", "-")

    # avoid using '/' in the part name, this behavior is undefined in craft-parts (craft-parts#1016)
    path = parsed_url.path.replace("/", "-")
    # avoid using '.' in the part name, this behavior is undefined in craft-parts (craft-parts#1016)
    path = path.replace(".", "-")

    # remove leading and following hyphens and the '.git' suffix
    path = path.strip("-").removesuffix(".git")

    if not domain_name.startswith("go-"):
        domain_name = f"go-{domain_name}"

    return f"{domain_name}-{path}".rstrip("-").lower()


def _create_final_part(parts: list[_GoPart]) -> dict[str, Any]:
    """Create the final part for a Go project.

    :param parts: A dictionary of parts data for all Go packages.

    :returns: A part definition to build the Go project using the dependencies.
    """
    final_part = {
        "plugin": "go",
        "source": ".",
        "build-snaps": ["go"],
        "build-environment": [
            {"GOFLAGS": "-json"},
            {"GOPROXY": "off"},
        ],
    }

    if parts:
        final_part["after"] = list(
            itertools.chain(*[list(part.part_definition.keys()) for part in parts])
        )

    return final_part
