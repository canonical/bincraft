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

"""Locating Go module roots beneath a directory tree."""

from __future__ import annotations

import os
import stat
from pathlib import Path

from bincraft.plugins.go.gomodproxy.modfile import read_mod_file
from bincraft.plugins.go.gomodproxy.zipselect import VCS_DIRS


def find_modules(root: str | Path) -> dict[str, str]:
    """Return the root directory of every module beneath ``root``.

    Keyed by module path. Does not descend into a module once found, so a
    monorepo staged as a single tree still yields one entry per module. A
    missing search root is not an error: it simply yields nothing.
    """
    root = os.path.abspath(root)  # noqa: PTH100 - see zipselect.list_module_files
    if not Path(root).is_dir():
        return {}

    found: dict[str, str] = {}
    for dirpath, dirnames, _filenames in os.walk(root):
        if Path(dirpath).name in VCS_DIRS:
            dirnames[:] = []
            continue

        gomod = Path(dirpath) / "go.mod"
        try:
            gomod_is_dir = stat.S_ISDIR(os.lstat(gomod).st_mode)
        except OSError:
            continue  # no go.mod here; keep descending

        if gomod_is_dir:
            continue  # go.mod exists but is itself a directory

        parsed = read_mod_file(gomod)
        if parsed.module_path and parsed.module_path not in found:
            found[parsed.module_path] = dirpath
        dirnames[:] = []  # do not descend into a module once found

    return found
