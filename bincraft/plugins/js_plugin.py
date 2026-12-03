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

"""The Bincraft JS plugin."""

from __future__ import annotations

import json
import os
import pathlib
import re
import shlex
from typing import TYPE_CHECKING, Any, Literal, cast

from craft_application import errors
from craft_parts.plugins.properties import PluginProperties
from typing_extensions import override

from bincraft import models
from bincraft.plugins.base_plugin import BincraftPlugin, SliceContext

if TYPE_CHECKING:
    from collections.abc import Iterable

BUILD_SCRIPT = (pathlib.Path(__file__).parent / "js" / "build.cjs").read_text()
"""The Node script that does the work of the build step.

A part with ``build-slices`` is built in a chroot that may hold nothing but
Bash and Node, so the build logic cannot rely on coreutils, npm or Python.

The script is read when this module is imported, because Craft Parts asks for
the build commands from inside that chroot, where the files of Bincraft are
not visible.
"""

_HEREDOC_DELIMITER = "BINCRAFT_JS_PLUGIN_EOF"

# The oldest version of Node that the plugin supports, for the build script and
# for the commands that it writes, as a major and a minor number. Keep in sync
# with the header of js/build.cjs.
_MINIMUM_NODE_VERSION = (18, 3)

NODEJS_DIR = pathlib.PurePosixPath("usr/share/nodejs")
"""Where every npm package is installed, relative to the root."""

_BIN_DIR = pathlib.PurePosixPath("usr/bin")
_DOC_DIR = pathlib.PurePosixPath("usr/share/doc")

# The names of packages that the build script accepts. Keep in sync with
# NAME_RE in js/build.cjs. To be used with fullmatch(), as the '$' of Python
# also matches before a final newline.
_NAME_RE = re.compile(
    r"^(?:@[A-Za-z0-9_-][A-Za-z0-9._-]*\/)?[A-Za-z0-9_-][A-Za-z0-9._-]*$"
)

# The top-level files that belong in the copyright slice. Keep in sync with
# LEGAL_RE in js/build.cjs.
_LEGAL_FILE_RE = re.compile(r"^(?:licen[sc]e|copying|notice|thirdpartynotices)", re.I)

_NODE_ESSENTIAL: dict[str, Any] = {
    # Node is not built for i386.
    "nodejs_bins": {"arch": ["amd64", "arm64", "armhf", "ppc64el", "riscv64", "s390x"]}
}

# The two forms of the commands that the build script writes: what the first
# line of each is, and the slices that it takes to run that line.
_NODE_WRAPPER = "#!/usr/bin/node"
_SHELL_WRAPPER = "#!/bin/sh"
# /bin is a symlink of base-files, and dash is the /bin/sh of Ubuntu.
_SHELL_ESSENTIALS: dict[str, Any] = {"base-files_bin": None, "dash_bins": None}

# What a shell wrapper may hand over to, and the slices that provide each
# interpreter. Keep in sync with COMMAND_INTERPRETERS in js/build.cjs.
_INTERPRETER_ESSENTIALS: dict[str, dict[str, Any]] = {
    "/usr/bin/node": _NODE_ESSENTIAL,
    "/bin/sh": {},
    "/bin/bash": {"bash_bins": None},
}


class JsPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the JS plugin."""

    plugin: Literal["js"] = "js"

    js_build_commands: list[str] | None = None
    """Commands that replace the default linking of dependencies and build.

    They run in the directory of the package.
    """

    js_ignore_entry_points: list[str] = []
    """Entry points of ``package.json`` that may be missing from the bin.

    Some packages declare a file that upstream does not publish either. Each
    entry is the target as ``package.json`` writes it.
    """

    source: str


class JsPlugin(BincraftPlugin):
    """Build an npm package into a bin.

    The plugin uses neither npm nor a registry. Its default build:

    1. Links ``node_modules/<name>`` to the dependencies found in the build
       root, under /usr/share/nodejs. They get there through ``build-slices``
       or ``build-packages``. A devDependency may also come from the tree
       staged by a ``js-npm-deps`` part.
    2. Runs the ``build`` script of ``package.json``, if there is one.
    3. Selects the files upstream would publish, following npm's rules.
    4. Fails if an entry point declared in ``package.json`` is not among
       them, then installs them.

    ``js-build-commands`` replaces steps 1 and 2, for a package whose
    ``build`` script needs npm or does not work as it is.
    ``js-ignore-entry-points`` lists entry points that step 4 accepts as
    missing.

    The package is installed to /usr/share/nodejs/<name>, where <name> is the
    npm name including any scope. Legal files, the README and the changelog
    go to /usr/share/doc/<bin>.

    Each entry of the ``bin`` field becomes a wrapper in /usr/bin: a Node
    script that runs the target of the entry as Node's main module, and needs
    no shell. A target that needs options of Node, or that is a shell script,
    gets a shell script that hands over to its interpreter instead. A target
    for any other interpreter fails the build, as the slice that provides the
    interpreter could not be named.

    The bin never contains a ``node_modules`` directory. The generated slices
    declare a symlink to each runtime dependency instead, and list the slice
    that provides it as an essential when the dependency is required.

    Node is not installed by the plugin: add ``base-files_bin``, ``bash_bins``
    and ``nodejs_bins`` to ``build-slices``, or provide Node through
    ``build-packages`` or ``build-snaps``. It must be Node 18.3 or later.
    """

    properties_class = JsPluginProperties

    @override
    def get_build_snaps(self) -> set[str]:
        """Return a set of required snaps to install in the build environment."""
        return set()

    @override
    def get_build_packages(self) -> set[str]:
        """Return a set of required packages to install in the build environment."""
        return set()

    @override
    def get_build_environment(self) -> dict[str, str]:
        """Return a dictionary with the environment to use in the build step."""
        return {
            # The plugin does not use npm. If a build script or a command of
            # the recipe does, an unreachable registry guarantees that it
            # cannot fetch, and so cannot vendor, anything.
            "npm_config_registry": "https://localhost:1",
        }

    @override
    def get_build_commands(self) -> list[str]:
        """Return a list of commands to run during the build step."""
        options = cast(JsPluginProperties, self._options)
        install = [
            *(
                f"--ignore-entry-point={entry}"
                for entry in options.js_ignore_entry_points
            ),
            "install",
        ]
        check = _get_node_version_check()
        if options.js_build_commands is None:
            return [check, _get_node_command("link", "build", *install)]
        return [check, *options.js_build_commands, _get_node_command(*install)]

    @override
    @classmethod
    def get_slices(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        *,
        is_multi_part: bool,
        context: SliceContext,
    ) -> dict[str, models.Slice]:
        """Generate the slices of the npm packages that a part installs.

        A package gets a ``libs`` slice, or ``types`` for an ``@types``
        package, and a ``scripts`` slice if it has commands. When the bin holds
        several packages, the slice names start with the name of the package,
        as in ``csv-parse-libs``, and two packages whose slices would get the
        same names are an error. The legal files go to ``copyright``.

        The slices that provide the dependencies are guessed from the names of
        the dependencies, so the result is a draft to review.
        """
        files = {pathlib.PurePosixPath(file) for file in primed_files}
        packages = _find_packages(files)
        # The name of the part is not used: a consumer of the bin knows the npm
        # name of what it depends on, and cannot know how a recipe named its parts.
        has_several_packages = is_multi_part or len(packages) > 1
        if has_several_packages:
            _check_slice_names(packages, context)

        slices: dict[str, models.Slice] = {}
        for name in packages:
            slices.update(
                _get_package_slices(
                    name, files, context, has_several_packages=has_several_packages
                )
            )

        legal_dir = _DOC_DIR / context.project_name
        legal_files = {
            f"/{file}": None
            for file in files
            if file.parent == legal_dir and _LEGAL_FILE_RE.match(file.name)
        }
        if legal_files:
            slices["copyright"] = models.Slice(contents=legal_files)

        return slices


def _get_node_version_check() -> str:
    """Get the command that stops the build if Node is too old for the build script.

    The build script cannot make this check itself. Node 12, which is the Node
    of Ubuntu 22.04, cannot parse the script, and reports a syntax error without
    running any of it. So the check is a command of its own, written in syntax
    that every version of Node accepts.

    Node reads it on its standard input, as it does the build script: on the
    command line, the message would be in the trace of every build.
    """
    major, minor = _MINIMUM_NODE_VERSION
    script = (
        'var version = process.versions.node.split(".").map(Number);\n'
        f"if (version[0] < {major} || (version[0] === {major} && version[1] < {minor})) "
        "{\n"
        f'  console.error("js plugin: Node.js {major}.{minor} or later is '
        'required, and the build environment has " + process.version + ". '
        'Ubuntu has a recent enough Node.js from 24.04.");\n'
        "  process.exit(1);\n"
        "}"
    )
    return f"node - <<'{_HEREDOC_DELIMITER}'\n{script}\n{_HEREDOC_DELIMITER}"


def _get_node_command(*arguments: str) -> str:
    """Get the command that runs the build script with the given arguments.

    The script reaches Node on its standard input, because a file of Bincraft's
    installation is not visible from inside a sliced build root.
    """
    return (
        f"node - {shlex.join(arguments)} <<'{_HEREDOC_DELIMITER}'\n"
        f"{BUILD_SCRIPT}\n"
        f"{_HEREDOC_DELIMITER}"
    )


def sanitise_name(name: str) -> str:
    """Turn an npm package name into the form used in bin and slice names.

    ``@scope/my_pkg`` gives ``scope-my-pkg``, which is how the bin of an npm
    package is named after it: ``js-scope-my-pkg``.
    Keep in sync with guessSlice() in js/build.cjs.
    """
    name = name.lstrip("@").replace("/", "-").replace("_", "-").lower()
    name = re.sub(r"[^a-z0-9-]", "", name)
    return re.sub(r"-{2,}", "-", name).strip("-")


def _is_types_package(name: str) -> bool:
    return name.startswith("@types/")


def _get_library_slice(name: str, *, has_several_packages: bool) -> str:
    """Get the name of the slice that holds the files of a package of the bin."""
    kind = "types" if _is_types_package(name) else "libs"
    return f"{sanitise_name(name)}-{kind}" if has_several_packages else kind


def _get_slice_reference(name: str, context: SliceContext) -> str:
    """Get the reference to the slice that provides an npm package.

    A package of the same bin is resolved exactly. For any other package, the
    bin is guessed from the name of the package, as Bincraft only sees one bin:
    ``js-<name>``, or ``ts-types-<name>`` for ``@types/<name>``.
    """
    if (context.prime_dir / NODEJS_DIR / name / "package.json").is_file():
        slice_name = _get_library_slice(name, has_several_packages=True)
        return f"{context.prefix}{context.project_name}_{slice_name}"
    if _is_types_package(name):
        types_name = sanitise_name(name.removeprefix("@types/"))
        return f"{context.prefix}ts-types-{types_name}_types"
    return f"{context.prefix}js-{sanitise_name(name)}_libs"


def _find_packages(files: Iterable[pathlib.PurePosixPath]) -> list[str]:
    """Find the npm packages installed among files, by their ``package.json``."""
    packages: set[str] = set()
    for file in files:
        if file.name != "package.json" or not file.is_relative_to(NODEJS_DIR):
            continue
        name_parts = file.parent.relative_to(NODEJS_DIR).parts
        # Deeper files are package.json files that a package ships.
        if len(name_parts) == (2 if name_parts[:1] and name_parts[0][0] == "@" else 1):
            packages.add("/".join(name_parts))
    return sorted(packages)


def _check_slice_names(packages: list[str], context: SliceContext) -> None:
    """Check that the slices of each package get names that no other package gets.

    Different npm names can be the same once sanitised, as ``@scope/pkg`` and
    ``scope-pkg`` are. The packages are compared with those of the whole bin,
    read from the prime directory, because the slices of a package that
    another part installs are merged with the slices of the same name.

    :raises CraftError: if a package has the sanitised name of another package
        of the bin.
    """
    nodejs_dir = context.prime_dir / NODEJS_DIR
    bin_packages = _find_packages(
        pathlib.PurePosixPath(manifest.relative_to(context.prime_dir))
        for pattern in ("*/package.json", "@*/*/package.json")
        for manifest in nodejs_dir.glob(pattern)
    )
    for name in packages:
        sanitised_name = sanitise_name(name)
        for other in bin_packages:
            if other != name and sanitise_name(other) == sanitised_name:
                raise errors.CraftError(
                    "Cannot generate the slices of the npm packages "
                    f"{name!r} and {other!r}.",
                    details=(
                        f"Both names become {sanitised_name!r} in the name of a "
                        "slice, so slices of the two packages would have the same "
                        "name."
                    ),
                    resolution="Build one of the two packages in another bin.",
                )


def _get_string_map(manifest: dict[str, Any], field: str) -> dict[str, str]:
    """Get a field of package.json that maps names to strings."""
    value = manifest.get(field)
    if not isinstance(value, dict):
        return {}
    items = cast("dict[Any, Any]", value).items()
    return {str(key): item for key, item in items if isinstance(item, str)}


def _get_dependency_target(name: str, spec: str) -> str:
    """Get the package a dependency resolves to.

    For an alias such as ``"my-alias": "npm:real-pkg@^1.0"``, it is the real package.
    """
    if not spec.startswith("npm:"):
        return name
    aliased = spec.removeprefix("npm:")
    version_separator = aliased.rfind("@")
    return aliased[:version_separator] if version_separator > 0 else aliased


def _get_dependencies(manifest: dict[str, Any]) -> dict[str, tuple[str, bool]]:
    """Get the runtime dependencies of a package.

    A dependency is left out if its name, or the package it stands for, is not
    a package name: both end up in the paths of the slice, and the build script
    does not link such a dependency either.

    :returns: A mapping of each name the package uses for a dependency to the
        package it stands for and whether the package is required.
    """
    dependencies = _get_string_map(manifest, "dependencies")
    peers = _get_string_map(manifest, "peerDependencies")
    optional = _get_string_map(manifest, "optionalDependencies")

    peers_meta = manifest.get("peerDependenciesMeta")
    optional_peers = (
        {
            str(name): "*"
            for name, meta in cast("dict[Any, Any]", peers_meta).items()
            if isinstance(meta, dict)
            and cast("dict[Any, Any]", meta).get("optional") is True
        }
        if isinstance(peers_meta, dict)
        else {}
    )

    # As in npm, an optional dependency overrides a regular one of the same
    # name, and a regular one overrides a peer. Keep in sync with
    # linkDependencies() in js/build.cjs, which makes the links declared here.
    specs = {**optional_peers, **peers, **dependencies, **optional}
    required = (
        dependencies.keys() | (peers.keys() - optional_peers.keys())
    ) - optional.keys()
    targets = {name: _get_dependency_target(name, spec) for name, spec in specs.items()}
    return {
        name: (target, name in required)
        for name, target in targets.items()
        if name != manifest.get("name")
        and _NAME_RE.fullmatch(name)
        and _NAME_RE.fullmatch(target)
    }


def _get_commands(manifest: dict[str, Any]) -> set[str]:
    """Get the names of the commands that a package declares in ``bin``.

    Keep in sync with packageCommands() in js/build.cjs.
    """
    commands = manifest.get("bin")
    if isinstance(commands, str):
        commands = {manifest.get("name"): commands}
    if not isinstance(commands, dict):
        return set()
    return {
        re.sub(r"[\\:]", "/", name).rpartition("/")[2]
        for name, target in cast("dict[Any, Any]", commands).items()
        if isinstance(name, str) and isinstance(target, str)
    } - {""}


def _get_wrapper_essentials(wrapper: pathlib.Path) -> dict[str, Any]:
    """Get the slices that a command needs to run.

    The build script writes a command in one of two forms: a Node script, or a
    shell script whose only line is ``exec <interpreter> ...``.

    :raises CraftError: if the command is in neither form, as the slices that
        anything else needs cannot be known.
    """
    with wrapper.open("rb") as file:
        text = file.read(4096).decode(errors="replace")
    first_line, _, rest = text.partition("\n")
    if first_line == _NODE_WRAPPER:
        return dict(_NODE_ESSENTIAL)
    if first_line == _SHELL_WRAPPER:
        match rest.partition("\n")[0].split(" "):
            case ["exec", interpreter, *_] if interpreter in _INTERPRETER_ESSENTIALS:
                return {**_SHELL_ESSENTIALS, **_INTERPRETER_ESSENTIALS[interpreter]}
    raise errors.CraftError(
        f"Cannot tell what the command {wrapper.name!r} needs to run.",
        details=(
            f"/{_BIN_DIR / wrapper.name} does not match either form of command "
            "that the js plugin writes, so the slices to list as essentials of "
            "its slice are unknown."
        ),
        resolution=(
            "Let the plugin write the commands that package.json declares in 'bin'."
        ),
    )


def _get_package_slices(
    name: str,
    files: set[pathlib.PurePosixPath],
    context: SliceContext,
    *,
    has_several_packages: bool,
) -> dict[str, models.Slice]:
    """Generate the ``libs`` or ``types`` slice of a package, and its ``scripts`` slice."""
    package_dir = NODEJS_DIR / name
    manifest_path = context.prime_dir / package_dir / "package.json"
    try:
        manifest = json.loads(manifest_path.read_text())
    except (OSError, ValueError) as error:
        raise errors.CraftError(
            f"Cannot generate the slices of the npm package {name!r}.",
            details=f"Cannot read {manifest_path}: {error}",
        ) from error
    if not isinstance(manifest, dict):
        raise errors.CraftError(
            f"Cannot generate the slices of the npm package {name!r}.",
            details=f"{manifest_path} is not a JSON object.",
        )
    manifest = cast("dict[str, Any]", manifest)

    # Each top-level entry is listed on its own. A single '<package>/**' would
    # conflict with the symlinks declared under '<package>/node_modules'.
    contents: dict[str, Any] = {}
    for file in files:
        if file.is_relative_to(package_dir):
            entry, *below = file.relative_to(package_dir).parts
            contents[f"/{package_dir / entry}{'/**' if below else ''}"] = None

    # Every runtime dependency is reached through a symlink, declared here
    # rather than shipped, as it only makes sense next to the slice it points
    # into. Only a required dependency is also an essential, so that an
    # optional one works once installed without being pulled in.
    essential: dict[str, Any] = {}
    for dependency, (target, is_required) in _get_dependencies(manifest).items():
        link = package_dir / "node_modules" / dependency
        contents[f"/{link}"] = {
            "symlink": os.path.relpath(NODEJS_DIR / target, link.parent)
        }
        if is_required:
            essential[_get_slice_reference(target, context)] = None

    library_slice = _get_library_slice(name, has_several_packages=has_several_packages)
    slices = {library_slice: models.Slice(essential=essential, contents=contents)}

    commands = sorted(
        command for command in _get_commands(manifest) if _BIN_DIR / command in files
    )
    if commands:
        # A library slice never needs Node: other runtimes and bundlers can use
        # it, and the slices Node itself needs could not depend on it. Only the
        # commands need an interpreter.
        scripts_essential: dict[str, Any] = {
            f"{context.prefix}{context.project_name}_{library_slice}": None
        }
        for command in commands:
            scripts_essential.update(
                _get_wrapper_essentials(context.prime_dir / _BIN_DIR / command)
            )
        scripts_slice = (
            f"{sanitise_name(name)}-scripts" if has_several_packages else "scripts"
        )
        slices[scripts_slice] = models.Slice(
            essential=scripts_essential,
            contents={f"/{_BIN_DIR / command}": None for command in commands},
        )

    return slices
