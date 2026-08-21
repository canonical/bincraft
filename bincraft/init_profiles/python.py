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
"""Functions for the "python" init profile."""

import json
import pathlib
import re
import subprocess
import tempfile
from dataclasses import dataclass
from typing import Any, cast

import craft_cli
import yaml
from craft_application.util import dump_yaml

# extract the package name from the requires-dist entry, so that "jinja2 >=3.1.5"
# yields "jinja2".
NAME_RE = re.compile(r"^([A-Z0-9][A-Z0-9._-]*[A-Z0-9])", flags=re.IGNORECASE)


def get_python_project_parts(name: str, project_dir: pathlib.Path) -> str:  # noqa: ARG001 (unused arg)
    """Generate the YAML for the parts for the project at ``project_dir`` and its dependencies."""
    # The generation happens in sequential steps:
    # First, use pip to generate a report of every package that the project requires.
    report = get_report(project_dir)

    # Next, strip down this report into a lightweight model with the data we need.
    packages = get_packages(report)

    # Convert this model into a set of parts.
    parts = get_parts(packages)

    # Finally, dump the parts to yaml.
    try:
        part_str = dump_yaml({"parts": parts})
    except yaml.YAMLError as err:
        raise craft_cli.errors.CraftError(
            message="Failed to process the Python sources.",
        ) from err

    return part_str


@dataclass
class PythonPackage:
    """Data about a Python package."""

    version: str
    deps: set[str]
    url: str


@dataclass
class Packages:
    """A model describing a Python package and all its runtime dependencies."""

    packages: dict[str, PythonPackage]
    package_order: list[str]
    """The order that the packages should be installed. The main package is the last item."""


def get_part_build_environment() -> dict[str, list[dict[str, str]]]:
    """Get the build environment to ensure pip is not hitting PyPI."""
    return {
        "build-environment": [
            {"PIP_NO_INDEX": "1"},
            # NOTE: This looks wrong, but it's the right syntax to make pip forego
            # build isolation (https://github.com/pypa/pip/issues/5735).
            # This is needed so that Pip will accept using e.g. setuptools from the
            # existing venv in order to build a wheel.
            {"PIP_NO_BUILD_ISOLATION": "0"},
            # This lets Pip see the packages that have already been staged as deps.
            {"PYTHONPATH": "${CRAFT_STAGE}/lib/python3.12/site-packages/"},
        ]
    }


def get_part_stage() -> dict[str, list[str]]:
    """Get the 'stage' declaration for parts.

    This 'stage' declaration ensures that only the Python package's files are migrated.
    This is needed because otherwise the "boilerplate" venv files from each part would
    generate a conflict.
    """
    return {
        "stage": [
            "-bin/activate*",
            "-bin/pip",
            "-bin/pip3*",
            "-bin/python*",
            "-lib/python3.12/site-packages/pip/",
            "-lib/python3.12/site-packages/pip-*dist-info/",
            "-pyvenv.cfg",
        ]
    }


BUILD_PACKAGES = {
    "setuptools": PythonPackage(
        version="v78.1.0",
        url="https://github.com/pypa/setuptools",
        deps=set(),
    ),
    "flit-core": PythonPackage(
        version="3.12.0",
        url="https://github.com/pypa/flit",
        deps={"setuptools"},
    ),
    "packaging": PythonPackage(
        version="24.2",
        url="https://github.com/pypa/packaging",
        deps={"setuptools", "flit-core"},
    ),
    "pathspec": PythonPackage(
        version="v0.12.1",
        url="https://github.com/cpburnz/python-pathspec",
        deps={"setuptools"},
    ),
    "setuptools-scm": PythonPackage(
        version="v8.2.0",
        url="https://github.com/pypa/setuptools-scm",
        deps={"packaging"},
    ),
    "pluggy": PythonPackage(
        version="1.5.0",
        url="https://github.com/pytest-dev/pluggy",
        deps={"setuptools-scm"},
    ),
    "trove-classifiers": PythonPackage(
        # hatchling validates classifiers against this list, so it must be
        # recent enough to know every classifier the resolved dependencies
        # declare (Python :: 3.15 broke the previous pin).
        version="2026.6.1.19",
        url="https://github.com/pypa/trove-classifiers",
        deps={"setuptools"},
    ),
    "hatchling": PythonPackage(
        version="hatchling-v1.27.0",
        url="https://github.com/pypa/hatch",
        deps={"packaging", "pathspec", "pluggy", "trove-classifiers"},
    ),
    "hatch-vcs": PythonPackage(
        version="v0.4.0",
        url="https://github.com/ofek/hatch-vcs",
        deps={"hatchling"},
    ),
}


def _run(cmd: list[str], cwd: pathlib.Path) -> str:
    """Run a command with subprocess and return the output.

    :param cmd: The command to run.
    :param cwd: The working directory to run the command in.

    :returns: The output of the command.
    """
    craft_cli.emit.debug(f"Running command: {' '.join(cmd)!r}")
    result = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, check=True)
    return result.stdout


def get_report(target: pathlib.Path) -> dict[str, Any]:
    """Get the metadata for the packages that are required to install ``target``."""
    with tempfile.TemporaryDirectory() as tmpdir:
        # Create a venv to update pip inside it because "--report" is reasonably recent.
        _run(["python3", "-m", "venv", tmpdir], target)
        pip = pathlib.Path(tmpdir) / "bin/pip"
        report_path = pathlib.Path(tmpdir) / "report.json"
        _run([str(pip), "install", "--upgrade", "pip"], target)
        _run(
            [
                str(pip),
                "install",
                "--dry-run",
                "--ignore-installed",
                "--report",
                str(report_path),
                str(target),
            ],
            target,
        )
        return cast(dict[str, Any], json.loads(report_path.read_text()))


def get_packages(report: dict[str, Any]) -> Packages:
    """Filter down a pip report into a Packages model."""
    packages: dict[str, PythonPackage] = {}

    # First, go over the report extracting all packages.
    for package in report.get("install", []):
        metadata = package["metadata"]

        name = normalize(metadata["name"])
        packages[name] = PythonPackage(
            version=metadata["version"],
            deps=get_dependencies(metadata),
            url=get_source(metadata),
        )

    if not packages:
        raise ValueError("Pip report contains no installed packages.")

    # Next, traverse the packages to figure out the order that they should be built,
    # so that the 'main' package, which requires everything else, comes last.
    required: set[str] = set(packages)
    processed: set[str] = set()
    packages_ordered: list[str] = []

    while required:
        # Do passes over the set of packages until all packages have been added to the
        # list. For each pass, add all packages whose dependencies have been parsed.
        # For example: the first pass will only add those packages that have no
        # dependencies at all. The second pass will then add the packages that only
        # need those that were added on the first pass, and so on. The last pass will
        # add the main package, and so it will come last on the list.
        cohort: set[str] = set()
        for package in required:
            deps = packages[package].deps
            if deps <= processed:
                cohort.add(package)

        if not cohort:
            # There's likely a circular dependency between the packages, we don't
            # handle this ourselves and bail out by adding all remaining packages.
            # The user will need to fix the parts declaration manually.
            craft_cli.emit.progress(
                f"The following packages have a circular dependency: {sorted(cohort)}",
                permanent=True,
            )
            cohort = set(required)

        required -= cohort
        processed |= cohort

        # Sort the set of packages processed on this pass. This isn't strictly necessary,
        # but it gives us a consistent order of packages and is the relative order in
        # which craft parts will build them.
        packages_ordered.extend(sorted(cohort))

    return Packages(packages=packages, package_order=packages_ordered)


def get_parts(packages: Packages) -> dict[str, Any]:
    """Create the parts spec for build all packages in ``packages``."""
    # Start with the build-time dependencies. Even packages that have no runtime
    # dependencies will come "after" these.
    parts = get_build_time_parts()

    for name in packages.package_order:
        package = packages.packages[name]
        parts[name] = build_part(package)

    main_package = packages.package_order[-1]
    main_part = parts[main_package]

    main_part["source"] = "."
    main_part.pop("source-tag")
    main_part.pop("source-type")
    # For the main part we want to include everything.
    main_part.pop("stage")

    return parts


def get_build_time_parts() -> dict[str, Any]:
    """Create a set of part declarations for parts that are only needed at build-time."""
    parts: dict[str, Any] = {}

    for name, package in BUILD_PACKAGES.items():
        part = parts[name] = build_part(package)
        part["prime"] = ["-*"]

    # Manual tweaks for setuptools
    build_env: list[dict[str, str]] = parts["setuptools"]["build-environment"]
    # This is required for setuptools specifically: without build isolation, Pip will
    # try to use the build system's setuptools package, which will probably fail from
    # being too old and is the wrong thing to do anyway.
    build_env.remove({"PIP_NO_BUILD_ISOLATION": "0"})
    # This is the part that comes before everything else.
    parts["setuptools"].pop("after")

    # packages that exist in subdirs
    parts["flit-core"]["source-subdir"] = "flit_core"
    parts["hatchling"]["source-subdir"] = "backend"

    parts["build-deps"] = {"plugin": "nil", "after": ["flit-core", "hatch-vcs"]}

    return parts


def build_part(package: PythonPackage) -> dict[str, Any]:
    """Create a part spec for a single python package."""
    return {
        "after": sorted(package.deps) if package.deps else ["build-deps"],
        "plugin": "python",
        # Explicitly declared an empty python-packages here, because the default value
        # of this Python plugin property includes setuptools and wheel.
        "python-packages": [],
        # The command here is quite specific: we use "python3 -m pip" to pick up the
        # "python3" from the virtual environment that has been staged by the "setuptools"
        # part, and we use "--prefix ${CRAFT_PART_INSTALL}" to tell pip to install the
        # package in the part's install dir - otherwise, it would install it straight
        # into stage. Since the parts are build in a specific order that takes the
        # dependencies of the packages into account, the result is that the install dir
        # will contain only the "installed version" of the part's Python source.
        "source": package.url,
        "source-type": "git",
        "source-tag": package.version,
        **get_part_build_environment(),
        **get_part_stage(),
    }


def get_source(metadata: dict[str, Any]) -> str:
    """Find the source repository for a package given its metadata."""
    if "project_url" in metadata:
        for url in sorted(metadata["project_url"]):
            # These were all found in the wild.
            candidates = ("Source,", "Source Code", "Code,", "Repository,")
            if any(url.startswith(c) for c in candidates):
                return cast(str, url.split(",", maxsplit=1)[1].strip())
    # If all else fails, default to the project homepage. If *that* fails, use a value
    # that we can document as "please fix this".
    return cast(str, metadata.get("home_page", "fixme-unable-to-parse-source"))


def normalize(name: str) -> str:
    """Normalize a package declaration into a 'canonical' form.

    This turns "craft-cli", "craft_cli", "Craft-Cli" and "craft.cli" all into "craft-cli".
    Ref: https://packaging.python.org/en/latest/specifications/name-normalization/#name-normalization
    """
    return re.sub(r"[-_.]+", "-", name).lower()


def get_dependencies(metadata: dict[str, Any]) -> set[str]:
    """Get the names of the dependencies of the package described by ``metadata``."""
    deps: set[str] = set()
    for dep in metadata.get("requires_dist", []):
        if ";" in dep:
            # NOTE: We don't do any environment parsing (like extra == "docs") here.
            continue
        if m := NAME_RE.match(dep):
            deps.add(normalize(m.group()))
    return deps
