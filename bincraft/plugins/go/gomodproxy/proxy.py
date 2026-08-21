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

"""Building the ``file://`` module proxy."""

from __future__ import annotations

import json
from collections.abc import Sequence
from pathlib import Path

from bincraft.plugins.go.gomodproxy.discovery import find_modules
from bincraft.plugins.go.gomodproxy.modfile import read_mod_file
from bincraft.plugins.go.gomodproxy.modpath import escape
from bincraft.plugins.go.gomodproxy.zipselect import list_module_files
from bincraft.plugins.go.gomodproxy.zipwriter import write_module_zip

# See zipwriter.py for the rationale behind a fixed zero time.
_INFO_TIME = "1970-01-01T00:00:00Z"


def build_proxy(
    require_path: str | Path, out: str | Path, scan: Sequence[str | Path]
) -> tuple[list[str], list[str]]:
    """Build a ``file://`` module proxy from local sources.

    Yields a tuple of ``(wired_modules, missing_modules)``.
    """
    out = Path(out)
    main_mod = read_mod_file(require_path)
    want = {r.path: r.version for r in main_mod.requires}

    located: dict[str, str] = {}
    for root in scan:
        for path, directory in find_modules(root).items():
            if path not in located:
                located[path] = directory

    wired: list[str] = []
    missing: list[str] = []

    for path, version in want.items():
        if path not in located:
            missing.append(f"{path} {version}")
            continue

        mod_dir = Path(located[path])
        files = list_module_files(mod_dir)

        # proxy layout: <out>/<escaped_module_path>/@v/
        at = out / escape(path) / "@v"
        at.mkdir(parents=True, exist_ok=True)
        ev = escape(version)

        write_module_zip(at / f"{ev}.zip", path, version, files)

        (at / f"{ev}.mod").write_bytes((mod_dir / "go.mod").read_bytes())

        info = json.dumps(
            {"Version": version, "Time": _INFO_TIME}, separators=(",", ":")
        )
        (at / f"{ev}.info").write_text(info + "\n")

        (at / "list").write_text(version + "\n")

        wired.append(f"{path} {version}")

    wired.sort()
    missing.sort()
    return wired, missing
