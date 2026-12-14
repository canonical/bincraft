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

import argparse
import json
import sys
from dataclasses import dataclass
from pathlib import Path
from typing import TYPE_CHECKING

from bincraft.plugins.go.gomodproxy.discovery import find_modules
from bincraft.plugins.go.gomodproxy.modfile import read_mod_file
from bincraft.plugins.go.gomodproxy.modpath import escape
from bincraft.plugins.go.gomodproxy.zipselect import list_module_files
from bincraft.plugins.go.gomodproxy.zipwriter import write_module_zip

if TYPE_CHECKING:
    from collections.abc import Sequence

# See zipwriter.py for the rationale behind a fixed zero time.
_INFO_TIME = "1970-01-01T00:00:00Z"


@dataclass(frozen=True)
class ProxyEntry:
    """A required module version resolved to a local source directory."""

    path: str
    version: str
    directory: Path


@dataclass(frozen=True)
class ProxyPlan:
    """The outcome of resolving a module's requirements against local sources.

    ``missing`` holds ``"<path> <version>"`` for every requirement that no
    scanned root provides.
    """

    wired: tuple[ProxyEntry, ...]
    missing: tuple[str, ...]


def plan_proxy(require_path: str | Path, scan: Sequence[str | Path]) -> ProxyPlan:
    """Resolve the requirements of the module at ``require_path``.

    Reads only. Earlier roots win, so a part's own staged slices take
    precedence over the shared stage.
    """
    main_mod = read_mod_file(require_path)
    want = {r.path: r.version for r in main_mod.requires}

    located: dict[str, str] = {}
    for root in scan:
        for path, directory in find_modules(root).items():
            if path not in located:
                located[path] = directory

    wired: list[ProxyEntry] = []
    missing: list[str] = []

    for path, version in want.items():
        if path in located:
            wired.append(ProxyEntry(path, version, Path(located[path])))
        else:
            missing.append(f"{path} {version}")

    return ProxyPlan(
        wired=tuple(sorted(wired, key=lambda e: (e.path, e.version))),
        missing=tuple(sorted(missing)),
    )


def write_proxy(plan: ProxyPlan, out: str | Path) -> None:
    """Write the ``file://`` proxy layout for every wired entry in ``plan``."""
    out = Path(out)

    for entry in plan.wired:
        # proxy layout: <out>/<escaped_module_path>/@v/
        at = out / escape(entry.path) / "@v"
        at.mkdir(parents=True, exist_ok=True)
        ev = escape(entry.version)

        files = list_module_files(entry.directory)
        write_module_zip(at / f"{ev}.zip", entry.path, entry.version, files)

        (at / f"{ev}.mod").write_bytes((entry.directory / "go.mod").read_bytes())

        info = json.dumps(
            {"Version": entry.version, "Time": _INFO_TIME}, separators=(",", ":")
        )
        (at / f"{ev}.info").write_text(info + "\n")

        (at / "list").write_text(entry.version + "\n")


def _main() -> int:
    parser = argparse.ArgumentParser(
        prog=f"{Path(sys.executable).name} -m {__spec__.name if __spec__ else __name__}",
        description="Build a file:// Go module proxy from local sources.",
    )
    parser.add_argument(
        "--require", required=True, help="go.mod declaring the requirements to resolve"
    )
    parser.add_argument("--out", required=True, help="proxy directory to write")
    parser.add_argument(
        "--scan",
        required=True,
        nargs="+",
        metavar="DIR",
        help="source roots to resolve requirements against, in precedence order",
    )
    args = parser.parse_args()

    plan = plan_proxy(args.require, args.scan)

    if plan.missing:
        print(
            f"gomodproxy: {len(plan.missing)} required dependencies are not staged:",
            file=sys.stderr,
        )
        for m in plan.missing:
            print(f"  {m}", file=sys.stderr)
        return 1

    write_proxy(plan, args.out)
    print(f"gomodproxy: wired {len(plan.wired)} dependencies")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(_main())
    except Exception as exc:  # noqa: BLE001 - single top-level error path
        print(f"gomodproxy: {exc}", file=sys.stderr)
        sys.exit(1)
