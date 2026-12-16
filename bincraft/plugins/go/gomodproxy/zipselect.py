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

"""Module-zip file selection, mirroring ``golang.org/x/mod/zip`` exactly.

A module's ``h1:`` hash is computed over its selected file set. Selecting one
file differently from the toolchain changes the hash and breaks every
consumer's ``go.sum``, so every rule here is strictly required.
"""

from __future__ import annotations

import os
import re
import stat
from dataclasses import dataclass
from pathlib import Path
from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from collections.abc import Sequence

VCS_DIRS = frozenset({".git", ".hg", ".svn", ".bzr"})

# Matches a "go1.N" prefix and ignores any trailing content, mirroring Go's
# fmt.Sscanf(vers, "go%d.%d", ...): Sscanf parses as much as it can from the
# start and does not require the whole string to match.
_VERSION_RE = re.compile(r"^go(\d+)\.(\d+)")


@dataclass(frozen=True, slots=True)
class ModuleFile:
    """One selected file, identified by its module-relative slash path."""

    rel: str
    abs: str


def lang_version(directory: str | Path) -> str:
    """Return the language version declared by a module's ``go.mod``.

    The result is a "go1.N" string. An absent go.mod or ``go`` directive
    yields "", which matches the behavior of ``golang.org/x/mod/zip``.
    """
    try:
        data = Path(directory, "go.mod").read_text()
    except OSError:
        return ""
    for line in data.split("\n"):
        i = line.find("//")
        if i >= 0:
            line = line[:i]  # noqa: PLW2901
        fields = line.split()
        if len(fields) != 2 or fields[0] != "go":  # noqa: PLR2004
            continue
        parts = fields[1].split(".", 2)
        if len(parts) < 2:  # noqa: PLR2004
            return ""
        return f"go{parts[0]}.{parts[1]}"
    return ""


def _at_least_go124(vers: str) -> bool:
    """Report whether a "go1.N" language version is go1.24 or later.

    go1.24 changed which files under a vendor directory belong to the module
    zip.
    """
    match = _VERSION_RE.match(vers)
    if not match:
        return False
    major, minor = int(match.group(1)), int(match.group(2))
    return major > 1 or (major == 1 and minor >= 24)  # noqa: PLR2004


def _is_vendored(name: str, vers: str) -> bool:
    """Report whether a slash-separated module-relative path is vendored.

    A vendored path is one inside a vendor directory that the module zip
    omits. A file directly inside ``vendor/`` is kept; only deeper entries
    are dropped. Both rules are gated on the module's own language version,
    reproducing ``golang.org/x/mod/zip`` exactly.
    """
    # vendor/modules.txt was part of the zip until go1.24 omitted it.
    if _at_least_go124(vers) and name == "vendor/modules.txt":
        return True

    if name.startswith("vendor/"):
        i = len("vendor/")
    elif "/vendor/" in name:
        # Before go1.24 the offset was measured from the start of the path
        # instead of from the match (golang.org/issue/37397), so a nested
        # directory such as "pkg/vendor/vendor.go" counted as vendored. That
        # behavior is preserved for older modules to keep their checksums.
        if _at_least_go124(vers):
            i = name.index("/vendor/") + len("/vendor/")
        else:
            i = len("/vendor/")
    else:
        return False
    return "/" in name[i:]


def _is_nested_module(directory: str) -> bool:
    """Report whether ``directory`` has its own ``go.mod`` (a submodule).

    Uses an ``lstat`` rather than following symlinks, matching
    ``os.Lstat(...); err == nil && !sub.IsDir()``: a go.mod that is itself a
    symlink (even a dangling one) still marks the directory as a separate
    module; only a go.mod that is itself a directory does not.
    """
    try:
        st = os.lstat(os.path.join(directory, "go.mod"))  # noqa: PTH118
    except OSError:
        return False
    return not stat.S_ISDIR(st.st_mode)


def list_module_files(
    directory: str | Path, exclude: Sequence[str | Path] = ()
) -> list[ModuleFile]:
    """Select the files that belong to the module rooted at ``directory``.

    Excluded: version control directories, nested modules, vendored
    packages, anything that is not a regular file (symlinks included,
    matching the module zip format), and any caller-supplied path such as a
    scratch directory.
    """
    # filepath.Abs in the reference implementation normalizes without
    # resolving symlinks; Path.resolve() would follow them and could compare
    # unequal to a caller-supplied exclude path that shares a symlinked
    # ancestor. os.path.abspath preserves that behavior exactly.
    root = os.path.abspath(directory)  # noqa: PTH100
    skip = {os.path.abspath(e) for e in exclude}  # noqa: PTH100
    vers = lang_version(root)

    files: list[ModuleFile] = []
    for dirpath, dirnames, filenames in os.walk(root):
        if dirpath in skip:
            dirnames[:] = []
            continue
        # The root itself always has its own go.mod (that is what makes it
        # the module root) and may coincidentally be named e.g. ".git" -
        # neither should prune it. The reference implementation reaches this
        # exemption by returning early when the walked path's root-relative
        # name is ".", before ever checking the VCS name or nested go.mod.
        if dirpath != root and (
            os.path.basename(dirpath) in VCS_DIRS or _is_nested_module(dirpath)  # noqa: PTH119
        ):
            dirnames[:] = []
            continue

        for name in filenames:
            path = os.path.join(dirpath, name)  # noqa: PTH118
            if path in skip:
                continue
            rel = os.path.relpath(path, root).replace(os.sep, "/")
            if _is_vendored(rel, vers):
                continue
            if not stat.S_ISREG(os.lstat(path).st_mode):
                continue  # symlinks and other non-regular files are excluded
            files.append(ModuleFile(rel=rel, abs=path))

    files.sort(key=lambda f: f.rel)
    return files
