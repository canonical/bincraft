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
"""Find the Debian packages that a Meson project needs to build."""

from __future__ import annotations

import argparse
import concurrent.futures
import dataclasses
import os
import pathlib
import sys
from collections.abc import Sequence

from craft_cli import CraftError

from bincraft import debian
from bincraft.plugins import meson_introspect

_WORKERS = min(8, os.cpu_count() or 1)

# Kinds of dependencies that the compiler or the C library provides.
_TOOLCHAIN_KINDS = {"system", "builtin", "internal"}


@dataclasses.dataclass(frozen=True)
class _Lookup:
    label: str
    name: str
    kind: str
    has_fallback: bool = False


@dataclasses.dataclass
class Resolution:
    """The packages needed to build a project."""

    packages: list[str] = dataclasses.field(default_factory=list)
    rejected: dict[str, str] = dataclasses.field(default_factory=dict)
    unresolved: list[str] = dataclasses.field(default_factory=list)


def resolve_build_packages(
    project_dir: pathlib.Path, arch_triplet: str | None = None
) -> Resolution:
    """Find the packages to install before configuring a Meson project.

    The dependencies, libraries and programs that the sources ask for are
    mapped to Debian packages. Those that cannot be installed together are
    left out, in order of preference.

    The compilers are not looked for here: which one meson uses depends on its
    own logic and on the environment, so it is left to meson_configure to
    install what meson reports as missing.

    :param project_dir: The directory containing the top-level meson.build.
    :param arch_triplet: The multiarch triplet of the target.

    :raises CraftError: If the project cannot be introspected.
    """
    project = meson_introspect.introspect_source(project_dir)
    resolution = Resolution()
    candidates: list[str] = []

    lookups: list[_Lookup] = []
    for dep in project.dependencies:
        if dep.kind in _TOOLCHAIN_KINDS:
            continue
        if not dep.name:
            continue
        if dep.name == "unknown":
            resolution.unresolved.append("dependency with a name not known statically")
            continue
        lookups.append(
            _Lookup(f"dependency {dep.name!r}", dep.name, dep.kind, dep.has_fallback)
        )
    lookups.extend(
        _Lookup(f"library {lib.name!r}", lib.name, "library")
        for lib in project.libraries
    )
    lookups.extend(
        _Lookup(f"program {prog.name!r}", prog.name, "program")
        for prog in project.programs
    )

    # Every lookup runs dpkg-query and apt-file, which take a while to scan
    # their indexes, so run them in parallel.
    with concurrent.futures.ThreadPoolExecutor(max_workers=_WORKERS) as pool:
        results = pool.map(
            lambda lookup: debian.find_packages(
                lookup.name, lookup.kind, arch_triplet=arch_triplet
            ),
            lookups,
        )
        for lookup, packages in zip(lookups, results, strict=True):
            if packages:
                candidates.extend(packages)
            elif not lookup.has_fallback:
                resolution.unresolved.append(lookup.label)

    selection = debian.select_installable(candidates)
    resolution.packages = selection.selected
    resolution.rejected = selection.rejected
    return resolution


def main(argv: Sequence[str] | None = None) -> int:
    """Print the packages to install to build a Meson project, one per line.

    Anything that needs attention is reported on the standard error.
    """
    parser = argparse.ArgumentParser(description=main.__doc__)
    parser.add_argument("project_dir", type=pathlib.Path)
    parser.add_argument("--arch-triplet", default=None)
    args = parser.parse_args(argv)

    try:
        resolution = resolve_build_packages(args.project_dir, args.arch_triplet)
    except CraftError as err:
        print(f"{err}\n{err.details or ''}".strip(), file=sys.stderr)
        return 1

    for item in resolution.unresolved:
        print(f"No package found for {item}.", file=sys.stderr)
    for package, reason in resolution.rejected.items():
        print(f"Not installing {package!r}: {reason}", file=sys.stderr)
    print("\n".join(resolution.packages))
    return 0


if __name__ == "__main__":
    sys.exit(main())
