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


def _read_meson(script: str) -> object:
    """Run a script that prints JSON with the Python interpreter of meson.

    :returns: The data that the script printed, or None if it failed.
    """
    try:
        result = subprocess.run(
            [*_meson_interpreter(), "-c", script],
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
