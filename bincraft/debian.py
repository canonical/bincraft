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
import re
import shutil
import subprocess
from collections.abc import Iterable

_NAME_RE = re.compile(r"^[A-Za-z0-9_.+-]+$")

# File patterns, as globs, that identify the package providing a dependency.
# The names are those used by meson for the dependency kinds.
_PATTERNS = {
    "pkgconfig": ["*/pkgconfig/{name}.pc"],
    "cmake": ["*/{name}Config.cmake", "*/{name}-config.cmake"],
    "config-tool": ["*/bin/{name}-config"],
    "library": ["*/lib{name}.so", "*/lib{name}.a"],
    "program": ["*/bin/{name}", "*/sbin/{name}"],
}

# Kinds provided by the toolchain or the C library rather than by a package.
_NO_PACKAGE = {"system", "builtin", "internal"}

# Kinds tried, in order, when the way a dependency is found is not known.
_GUESS_ORDER = ["pkgconfig", "cmake", "config-tool"]


def find_packages(name: str, kind: str = "unknown") -> list[str]:
    """Find the Debian packages providing a dependency.

    Installed packages are searched with dpkg, and the archive contents with
    apt-file, when available. The results are merged, because an installed
    package may provide a file that the package a build needs also provides.

    :param name: The dependency name, such as "glib-2.0" for a pkg-config
        module, "m" for a library or "sh" for a program.
    :param kind: How the dependency is found: "pkgconfig", "cmake",
        "config-tool", "library" or "program". The kinds provided by the
        toolchain ("system", "builtin" and "internal") have no package.
        With "unknown", the pkg-config, cmake and config-tool kinds are tried
        in that order.

    :returns: The sorted package names, or an empty list if no package could
        be found.
    """
    if not _NAME_RE.match(name):
        return []

    if kind in _NO_PACKAGE:
        return []

    kinds = _GUESS_ORDER if kind == "unknown" else [kind]
    for candidate in kinds:
        patterns = [p.format(name=name) for p in _PATTERNS.get(candidate, [])]
        if packages := _search(patterns):
            return packages
    return []


def _search(patterns: list[str]) -> list[str]:
    return sorted({*_dpkg_search(patterns), *_apt_file_search(patterns)})


def _dpkg_search(patterns: list[str]) -> list[str]:
    packages: set[str] = set()
    for pattern in patterns:
        result = _run(["dpkg-query", "--search", pattern])
        for line in (result or "").splitlines():
            owners, sep, _ = line.partition(": /")
            if not sep:
                continue
            packages.update(owner.strip().split(":")[0] for owner in owners.split(","))
    return sorted(packages)


def _apt_file_search(patterns: list[str]) -> list[str]:
    if shutil.which("apt-file") is None:
        return []
    packages: set[str] = set()
    for pattern in patterns:
        regexp = ".*".join(re.escape(part) for part in pattern.split("*")) + "$"
        result = _run(["apt-file", "search", "--regexp", "--package-only", regexp])
        packages.update(line.strip() for line in (result or "").splitlines())
    packages.discard("")
    return sorted(packages)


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

    Each package is added in turn to the set that has been accepted so far,
    and kept only if apt can still resolve the whole set. This rules out
    packages that conflict with another one or whose dependencies cannot be
    satisfied, according to the apt configuration of this system.

    :param packages: The candidate package names, in order of preference.

    :returns: The selected packages and, for each rejected one, the reason.
    """
    selected: list[str] = []
    rejected: dict[str, str] = {}
    for package in dict.fromkeys(packages):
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
