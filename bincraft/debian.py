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
"""Map build dependencies to the Debian packages that provide them."""

from __future__ import annotations

import dataclasses
import os
import posixpath
import re
import shutil
import subprocess
import sys
from collections.abc import Iterable

_NAME_RE = re.compile(r"^[A-Za-z0-9_.+-]+$")
_PACKAGE_RE = re.compile(r"^[a-z0-9][a-z0-9+.-]+$")

# File patterns, as globs, that identify the package providing a dependency.
# The names are those used by meson for the dependency kinds.
_PATTERNS = {
    "pkgconfig": ["*/pkgconfig/{name}.pc"],
    "cmake": ["*/{name}Config.cmake", "*/{name}-config.cmake"],
    "config-tool": ["*/bin/{name}-config"],
    "library": ["*/lib{name}.so", "*/lib{name}.a"],
    "program": ["*/bin/{name}", "*/sbin/{name}"],
    "vapi": ["*/vapi/{name}.vapi"],
}

# Where the files found for each kind may be, so that packages shipping the
# same file for another architecture or toolchain are left out. The entries are
# directories that must contain the file, or that must be a parent of it when
# the second item is True. "{triplet}" is the multiarch triplet of the target.
_LOCATIONS = {
    "pkgconfig": (
        [
            "/usr/lib/{triplet}/pkgconfig",
            "/lib/{triplet}/pkgconfig",
            "/usr/lib/pkgconfig",
            "/usr/share/pkgconfig",
        ],
        False,
    ),
    "cmake": (
        ["/usr/lib/{triplet}/", "/lib/{triplet}/", "/usr/lib/cmake/", "/usr/share/"],
        True,
    ),
    "config-tool": (["/usr/bin", "/usr/sbin", "/bin", "/sbin"], False),
    "library": (
        ["/usr/lib/{triplet}", "/lib/{triplet}", "/usr/lib", "/lib"],
        False,
    ),
    "program": (["/usr/bin", "/usr/sbin", "/bin", "/sbin"], False),
    "vapi": (["/usr/share/"], True),
}

# Kinds provided by the toolchain or the C library rather than by a package.
_NO_PACKAGE = {"system", "builtin", "internal"}

# Kinds tried, in order, when the way a dependency is found is not known.
_GUESS_ORDER = ["pkgconfig", "cmake", "config-tool"]


def find_packages(
    name: str, kind: str = "unknown", *, arch_triplet: str | None = None
) -> list[str]:
    """Find the Debian packages providing a dependency.

    Installed packages are searched with dpkg first: when one provides the
    file, it is the answer, as nothing else needs to be installed. Otherwise
    the archive contents are searched with apt-file, when available.

    :param name: The dependency name, such as "glib-2.0" for a pkg-config
        module, "m" for a library or "sh" for a program.
    :param kind: How the dependency is found: "pkgconfig", "cmake",
        "config-tool", "library", "program" or "vapi", for a Vala binding. The
        kinds provided by the
        toolchain ("system", "builtin" and "internal") have no package.
        With "unknown", the pkg-config, cmake and config-tool kinds are tried
        in that order.
    :param arch_triplet: The multiarch triplet of the target, such as
        "x86_64-linux-gnu". When given, only the packages that ship the file
        in a location used for that target are returned, which leaves out the
        32-bit, cross-compilation and vendor-specific ones.

    :returns: The package names, or an empty list if no package could
        be found. The packages that ship the file in the directories of the
        target triplet come first.
    """
    if not _NAME_RE.match(name):
        return []

    if kind in _NO_PACKAGE:
        return []

    kinds = _GUESS_ORDER if kind == "unknown" else [kind]
    for candidate in kinds:
        patterns = [p.format(name=name) for p in _PATTERNS.get(candidate, [])]
        # What an installed package provides needs nothing else, and the
        # others that provide it, such as alternatives, may conflict with it.
        if packages := _rank_owners(_dpkg_search(patterns), candidate, arch_triplet):
            return packages
        if packages := _rank_owners(
            _apt_file_search(patterns), candidate, arch_triplet
        ):
            return packages
    return []


def _rank_owners(
    owners: list[tuple[str, str]], kind: str, arch_triplet: str | None
) -> list[str]:
    """Return the owners of the files in the expected locations, best first."""
    ranks: dict[str, int] = {}
    for package, path in owners:
        if _is_in_location(path, kind, arch_triplet):
            rank = _rank(path, arch_triplet)
            ranks[package] = min(rank, ranks.get(package, rank))
    return sorted(ranks, key=lambda package: (ranks[package], package))


def _rank(path: str, arch_triplet: str | None) -> int:
    """Rank 0 a file in the directories of the target triplet, 1 any other."""
    if arch_triplet is not None and path.startswith(
        (f"/usr/lib/{arch_triplet}/", f"/lib/{arch_triplet}/")
    ):
        return 0
    return 1


def _is_in_location(path: str, kind: str, arch_triplet: str | None) -> bool:
    if arch_triplet is None:
        return True

    templates, is_parent = _LOCATIONS[kind]
    for template in templates:
        directory = template.format(triplet=arch_triplet)
        if is_parent:
            if path.startswith(directory.rstrip("/") + "/"):
                return True
        elif posixpath.dirname(path) == directory:
            return True
    return False


def _parse_owners(output: str | None) -> list[tuple[str, str]]:
    """Parse "package[:arch], package: /path" lines into (package, path) pairs."""
    owners = []
    for line in (output or "").splitlines():
        packages, sep, path = line.partition(": /")
        if not sep:
            continue
        names = [package.strip().split(":")[0] for package in packages.split(",")]
        # dpkg-query also lists diversions, as "diversion by <package> from".
        if all(_PACKAGE_RE.match(name) for name in names):
            owners.extend((name, "/" + path.strip()) for name in names)
    return owners


def _dpkg_search(patterns: list[str]) -> list[tuple[str, str]]:
    owners: list[tuple[str, str]] = []
    for pattern in patterns:
        owners.extend(_parse_owners(_run(["dpkg-query", "--search", pattern])))
    return owners


def _apt_file_search(patterns: list[str]) -> list[tuple[str, str]]:
    if shutil.which("apt-file") is None:
        return []
    owners: list[tuple[str, str]] = []
    for pattern in patterns:
        regexp = ".*".join(re.escape(part) for part in pattern.split("*")) + "$"
        owners.extend(_parse_owners(_run(["apt-file", "search", "--regexp", regexp])))
    return owners


def _run(cmd: list[str]) -> str | None:
    try:
        result = subprocess.run(cmd, capture_output=True, text=True, check=True)
    except (FileNotFoundError, subprocess.CalledProcessError):
        return None
    return result.stdout


@dataclasses.dataclass(frozen=True)
class Selection:
    """The result of choosing which candidate packages to install together."""

    selected: list[str]
    rejected: dict[str, str]


def select_installable(packages: Iterable[str]) -> Selection:
    """Choose the packages that can be installed together.

    If apt can resolve all the packages at once, they are all selected.
    Otherwise each one is added in turn to the set that has been accepted so
    far, and kept only if apt can still resolve the whole set. This rules out
    packages that conflict with another one or whose dependencies cannot be
    satisfied, according to the apt configuration of this system.

    :param packages: The candidate package names, in order of preference.

    :returns: The selected packages and, for each rejected one, the reason.
    """
    candidates = list(dict.fromkeys(packages))
    if candidates and _simulate_install(candidates) is None:
        return Selection(candidates, {})

    selected: list[str] = []
    rejected: dict[str, str] = {}
    for package in candidates:
        error = _simulate_install([*selected, package])
        if error is None:
            selected.append(package)
        else:
            rejected[package] = error
    return Selection(selected, rejected)


def _simulate_install(packages: list[str]) -> str | None:
    cmd = [
        "apt-get",
        "--simulate",
        "--quiet",
        "--no-install-recommends",
        "install",
        *packages,
    ]
    try:
        subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            check=True,
            env={**os.environ, "LC_ALL": "C"},
        )
    except FileNotFoundError:
        return "apt-get is not installed"
    except subprocess.CalledProcessError as err:
        for line in (err.stderr or "").splitlines():
            if line.startswith(("E:", "Error:")):
                return line.strip()
        return "apt-get cannot install it"
    return None


def ensure_contents_index() -> None:
    """Download the contents index that apt-file searches, if it is missing.

    Once apt-file is installed, every "apt-get update" also fetches the
    contents index, so it only needs to be fetched here the first time, such
    as in a new build environment. Repositories that do not publish one are
    not waited for.
    """
    if shutil.which("apt-file") is None:
        return
    targets = _run(["apt-get", "indextargets", "--format", "$(CREATED_BY)"])
    if any(line.startswith("Contents-deb") for line in (targets or "").splitlines()):
        return
    # Its progress goes to the standard error, as the standard output of the
    # resolution is the list of packages to install.
    subprocess.run(["apt-file", "update"], check=True, stdout=sys.stderr)
