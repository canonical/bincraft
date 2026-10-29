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
import subprocess
import sys
from collections.abc import Sequence

from craft_cli import CraftError

from bincraft import debian
from bincraft.plugins import meson_data, meson_introspect

_WORKERS = min(8, os.cpu_count() or 1)

# Kinds of dependencies that the compiler or the C library provides.
_TOOLCHAIN_KINDS = {"system", "builtin", "internal"}


# The kinds of lookups that meson's dependency methods map to.
_METHOD_LOOKUPS = {"config-tool": "program"}


@dataclasses.dataclass(frozen=True)
class _Lookup:
    """Something to find a package for.

    :param alternatives: The kinds and names to look for, in order, until
        one has a package.
    """

    label: str
    alternatives: tuple[tuple[str, str], ...]
    required: bool = True


@dataclasses.dataclass
class Resolution:
    """The packages needed to build a project."""

    packages: list[str] = dataclasses.field(default_factory=list)
    rejected: dict[str, str] = dataclasses.field(default_factory=dict)
    missing: list[str] = dataclasses.field(default_factory=list)
    unresolved: list[str] = dataclasses.field(default_factory=list)
    unnamed: int = 0


def resolve_build_packages(
    project_dir: pathlib.Path, arch_triplet: str | None = None
) -> Resolution:
    """Find the packages to install before configuring a Meson project.

    The compilers, dependencies, libraries and programs that the sources ask
    for are mapped to Debian packages. Those that cannot be installed together are
    left out, in order of preference.

    Which compiler meson uses depends on its own logic and on the environment,
    so those of the languages of the project are the candidates that meson
    tries, as meson itself lists them, and the first one that has a package is
    chosen. Nothing is needed when one of them is already installed.

    :param project_dir: The directory containing the top-level meson.build.
    :param arch_triplet: The multiarch triplet of the target.

    :raises CraftError: If the project cannot be introspected.
    """
    project = meson_introspect.introspect_source(project_dir)
    resolution = Resolution()
    candidates: list[str] = []

    lookups: list[_Lookup] = [
        _Lookup(
            f"compiler for {language!r}", tuple(("program", name) for name in names)
        )
        for language, names in meson_data.missing_compilers(project.languages).items()
    ]
    known = meson_data.meson_dependency_data()
    for dep in project.dependencies:
        if dep.kind in _TOOLCHAIN_KINDS or not dep.name:
            continue
        if dep.name == "unknown":
            resolution.unnamed += 1
            continue
        alternatives = _dependency_alternatives(dep, known)
        if alternatives:
            lookups.append(
                _Lookup(
                    f"dependency {dep.name!r}",
                    alternatives,
                    dep.required is True and not dep.conditional,
                )
            )
    lookups.extend(
        _Lookup(
            f"library {lib.name!r}",
            (("vapi" if lib.language == "vala" else "library", lib.name),),
            lib.required is True,
        )
        for lib in project.libraries
    )
    lookups.extend(
        _Lookup(
            f"program {prog.name!r}", (("program", prog.name),), prog.required is True
        )
        for prog in project.programs
    )

    # Every lookup runs dpkg-query and apt-file, which take a while to scan
    # their indexes, so run them in parallel.
    with concurrent.futures.ThreadPoolExecutor(max_workers=_WORKERS) as pool:
        results = pool.map(
            lambda lookup: _find_packages(lookup, arch_triplet),
            lookups,
        )
        for lookup, packages in zip(lookups, results, strict=True):
            if packages:
                candidates.extend(packages)
            elif lookup.required:
                resolution.missing.append(lookup.label)
            else:
                resolution.unresolved.append(lookup.label)

    selection = debian.select_installable(candidates)
    resolution.packages = selection.selected
    resolution.rejected = selection.rejected
    return resolution


def _dependency_alternatives(
    dep: meson_introspect.MesonDependency,
    known: dict[str, list[tuple[str, str]]],
) -> tuple[tuple[str, str], ...]:
    """Return how to look for a dependency, as meson does.

    For the dependencies that meson knows by name, this is how it looks for
    them, restricted to the method that the project requests, if any. None
    is needed for those that the compiler or the C library provide.
    """
    if dep.name not in known:
        return ((dep.kind, dep.name),)
    alternatives = tuple(known[dep.name])
    if not alternatives or dep.kind == "unknown":
        return alternatives
    kind = _METHOD_LOOKUPS.get(dep.kind, dep.kind)
    return tuple(a for a in alternatives if a[0] == kind) or ((dep.kind, dep.name),)


def _find_packages(lookup: _Lookup, arch_triplet: str | None) -> list[str]:
    """Find the packages for the first of the alternatives that has some."""
    for kind, name in lookup.alternatives:
        if packages := debian.find_packages(name, kind, arch_triplet=arch_triplet):
            return packages
    return []


def main(argv: Sequence[str] | None = None) -> int:
    """Print the packages to install to build a Meson project, one per line.

    Anything that needs attention is reported on the standard error.
    """
    parser = argparse.ArgumentParser(description=main.__doc__)
    parser.add_argument("project_dir", type=pathlib.Path)
    parser.add_argument("--arch-triplet", default=None)
    args = parser.parse_args(argv)

    try:
        debian.ensure_contents_index()
        resolution = resolve_build_packages(args.project_dir, args.arch_triplet)
    except CraftError as err:
        print(f"{err}\n{err.details or ''}".strip(), file=sys.stderr)
        return 1
    except subprocess.CalledProcessError as err:
        print(f"Cannot update the apt-file index: {err}", file=sys.stderr)
        return 1

    if resolution.unnamed:
        print(
            f"Cannot look for {resolution.unnamed} dependencies whose name is "
            "only known when configuring: list them in build-packages.",
            file=sys.stderr,
        )
    for item in resolution.unresolved:
        print(f"Skipping the optional {item}: no package provides it.", file=sys.stderr)
    for package, reason in resolution.rejected.items():
        print(f"Not installing {package!r}: {reason}", file=sys.stderr)
    if resolution.missing:
        for item in resolution.missing:
            print(f"No package provides the required {item}.", file=sys.stderr)
        return 1
    print("\n".join(resolution.packages))
    return 0


if __name__ == "__main__":
    sys.exit(main())
