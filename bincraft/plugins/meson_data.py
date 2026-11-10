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
"""Read what meson knows about the tools and dependencies it looks for."""

from __future__ import annotations

import dataclasses
import json
import os
import pathlib
import shlex
import shutil
import subprocess
from collections.abc import Iterable, Mapping

# The candidate programs for each language and the environment variable that
# overrides them. Meson keeps them in these modules, and its own env2mfile
# script reads them from there.
# The variables were only gathered there in meson 0.64, so older ones get none.
_COMPILERS_SCRIPT = """\
import json
from mesonbuild.compilers.detect import defaults
try:
    from mesonbuild.envconfig import ENV_VAR_COMPILER_MAP
except ImportError:
    ENV_VAR_COMPILER_MAP = {}
print(json.dumps({"defaults": defaults, "env": ENV_VAR_COMPILER_MAP}))
"""


# How meson looks for the dependencies it knows about, from the factories that
# it registers in mesonbuild.dependencies, in the order it tries them. The
# config tools are programs. Those that meson first looks for in the compiler
# or the C library, such as threads or dl, need nothing.
_DEPENDENCIES_SCRIPT = """\
import functools
import json
from mesonbuild.dependencies import packages

KINDS = {"pkg-config": "pkgconfig", "cmake": "cmake", "config-tool": "program"}


def lookups(method, factory):
    kind = KINDS.get(method)
    if kind is None or not isinstance(factory, functools.partial):
        return []
    if kind == "program":
        return [["program", tool] for tool in getattr(factory.func, "tools", None) or []]
    if factory.args and isinstance(factory.args[0], str):
        return [[kind, factory.args[0]]]
    return []


data = {}
for name in sorted(set(packages.defaults) | set(packages.data)):
    try:
        entry = packages[name]
    except Exception:
        continue
    methods = getattr(entry, "methods", None)
    classes = getattr(entry, "classes", None)
    if not methods or classes is None:
        continue
    values = [getattr(method, "value", method) for method in methods]
    if values[0] in ("system", "builtin") or "builtin" in values:
        data[name] = []
        continue
    found = [
        item
        for method, value in zip(methods, values)
        for item in lookups(value, classes.get(method))
    ]
    if found:
        data[name] = found
print(json.dumps(data))
"""


# The subprojects of a project, as meson's own wrap resolver finds them: those
# that a wrap file describes, and the directories under "subprojects" without
# one. The source and the patches tell where they come from.
_SUBPROJECTS_SCRIPT = """\
import json
import os
import sys
from mesonbuild.wrap.wrap import Resolver

source_dir, subdir = sys.argv[1:3]
root = os.path.join(source_dir, subdir)
data = {}
for name, wrap in Resolver(source_dir, subdir).wraps.items():
    values = dict(wrap.values)
    directory = os.path.join(root, values.get("directory", wrap.directory))
    cached = values.get("source_filename")
    data[name] = {
        "type": wrap.type,
        "directory": os.path.relpath(directory, source_dir),
        "source": values.get("url") or values.get("source_url"),
        "revision": values.get("revision"),
        "patched": any(
            key in values
            for key in ("diff_files", "patch_directory", "patch_url", "patch_filename")
        ),
        "present": os.path.isfile(os.path.join(directory, "meson.build"))
        or bool(cached and os.path.isfile(os.path.join(root, "packagecache", cached))),
        "dependencies": sorted(wrap.provided_deps),
        "programs": sorted(wrap.provided_programs),
    }
print(json.dumps(data))
"""


@dataclasses.dataclass(frozen=True)
class MesonSubproject:
    """A subproject of a Meson project.

    :param type: The type of its wrap file, such as "git" or "file", or None
        for a directory under "subprojects" that has no wrap file.
    :param directory: Where its source is, relative to the project.
    :param source: Where its wrap file fetches it from, if it has one.
    :param revision: The revision that its wrap file fetches, if any.
    :param patched: Whether its wrap file patches the source it fetches.
    :param present: Whether its source is in the source tree, so that meson
        would not need to fetch it.
    :param dependencies: The dependencies that it provides.
    :param programs: The programs that it provides.
    """

    name: str
    type: str | None
    directory: str = ""
    source: str | None = None
    revision: str | None = None
    patched: bool = False
    present: bool = False
    dependencies: tuple[str, ...] = ()
    programs: tuple[str, ...] = ()

    @property
    def is_remote(self) -> bool:
        """Whether it comes from elsewhere, rather than being part of the project.

        That is the case of every subproject that a wrap file describes, even
        when its source is in the tree, as it was fetched or released with it.
        """
        return self.type is not None

    def describe(self) -> str:
        """Describe where it comes from, for messages."""
        if not self.is_remote:
            return f"subproject {self.name!r}, shipped in the source tree"
        origin = self.source or "an unknown source"
        if self.revision:
            origin += f" at {self.revision}"
        patches = ", patched" if self.patched else ""
        return f"subproject {self.name!r} ({self.type} wrap of {origin}{patches})"


def meson_subprojects(
    project_dir: pathlib.Path, subprojects_dir: str = "subprojects"
) -> dict[str, MesonSubproject]:
    """Get the subprojects of a Meson project, as meson finds them.

    :param project_dir: The directory containing the top-level meson.build.
    :param subprojects_dir: The directory of the subprojects, relative to it.

    :returns: The subprojects by name, or nothing if meson cannot be read.
    """
    data = _read_meson(_SUBPROJECTS_SCRIPT, str(project_dir), subprojects_dir)
    if not isinstance(data, dict):
        return {}
    try:
        return {
            name: MesonSubproject(
                name=name,
                type=item["type"],
                directory=item["directory"],
                source=item["source"],
                revision=item["revision"],
                patched=item["patched"],
                present=item["present"],
                dependencies=tuple(item["dependencies"]),
                programs=tuple(item["programs"]),
            )
            for name, item in data.items()
        }
    except (TypeError, KeyError):
        return {}


def meson_dependency_data() -> dict[str, list[tuple[str, str]]]:
    """Get how meson looks for the dependencies that it knows by name.

    Meson finds some dependencies with its own logic rather than by their
    name, such as "threads", "curses" or "sdl2", and it registers how in
    mesonbuild.dependencies.

    :returns: For each such dependency, the ways to look for it, as kinds and
        names such as ("pkgconfig", "libpcap") or ("program", "sdl2-config"),
        in the order meson tries them. The list is empty when the compiler or
        the C library provides it. The mapping is empty if meson cannot be
        read.
    """
    data = _read_meson(_DEPENDENCIES_SCRIPT)
    if not isinstance(data, dict):
        return {}
    try:
        return {
            name: [(kind, value) for kind, value in lookups]
            for name, lookups in data.items()
        }
    except (TypeError, ValueError):
        return {}


def meson_compiler_data() -> tuple[dict[str, list[str]], dict[str, str]]:
    """Get the compilers that meson tries for each language.

    The data is read from meson itself, with the Python interpreter that runs
    it, so that it is the one of the installed version.

    :returns: The candidate programs of each language, in the order that
        meson tries them, and the environment variable that sets the compiler
        of each language. Both are empty if meson cannot be read.
    """
    data = _read_meson(_COMPILERS_SCRIPT)
    if not isinstance(data, dict):
        return {}, {}
    try:
        return dict(data["defaults"]), dict(data["env"])
    except (TypeError, KeyError, ValueError):
        return {}, {}


def _read_meson(script: str, *args: str) -> object:
    """Run a script that prints JSON with the Python interpreter of meson.

    :returns: The data that the script printed, or None if it failed.
    """
    try:
        result = subprocess.run(
            [*_meson_interpreter(), "-c", script, *args],
            capture_output=True,
            text=True,
            check=True,
        )
        return json.loads(result.stdout)
    except (OSError, subprocess.CalledProcessError, ValueError):
        return None


def _meson_interpreter() -> list[str]:
    """Return the command that runs the Python interpreter of meson."""
    meson = shutil.which("meson")
    if meson is not None:
        try:
            with pathlib.Path(meson).open(encoding="utf-8") as script:
                first_line = script.readline()
        except (OSError, UnicodeDecodeError):
            first_line = ""
        if first_line.startswith("#!") and (command := shlex.split(first_line[2:])):
            return command
    return ["python3"]


def missing_compilers(
    languages: Iterable[str], environ: Mapping[str, str] = os.environ
) -> dict[str, list[str]]:
    """Find the languages for which meson would not find a compiler.

    Meson uses the first program that exists among the candidates for a
    language, or the one that the environment sets, so a language needs a
    compiler to be installed only if none of those is in the PATH.

    :param languages: The languages of the project, as meson names them.
    :param environ: The environment that meson runs in.

    :returns: For each such language, the programs that meson tries, in
        order. Which package provides one of them is for the caller to find.
    """
    defaults, variables = meson_compiler_data()
    missing: dict[str, list[str]] = {}
    for language in dict.fromkeys(languages):
        if language not in defaults:
            continue
        candidates = defaults[language]
        if (value := environ.get(variables.get(language, ""), "")) and (
            command := shlex.split(value)
        ):
            candidates = [command[0]]
        if not any(shutil.which(candidate) for candidate in candidates):
            missing[language] = candidates
    return missing
