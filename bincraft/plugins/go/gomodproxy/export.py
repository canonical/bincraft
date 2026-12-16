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

"""Exporting a single module's source tree."""

from __future__ import annotations

import shutil
import sys
from pathlib import Path
from typing import TYPE_CHECKING

from bincraft.plugins.go.gomodproxy.modfile import read_mod_file
from bincraft.plugins.go.gomodproxy.zipselect import list_module_files

if TYPE_CHECKING:
    from collections.abc import Sequence


def export_module(
    from_dir: str | Path, src_root: str | Path, exclude: Sequence[str | Path] = ()
) -> None:
    """Copy the module rooted at ``from_dir`` into ``src_root/<module path>``.

    Only the files that would appear in the module's zip archive are
    exported. Everything is written non-executable: the filesystem policy
    allows executables only under the binary directories, and the module
    checksum ignores file modes anyway.
    """
    from_dir = Path(from_dir)
    src_root = Path(src_root)

    parsed = read_mod_file(from_dir / "go.mod")
    if not parsed.module_path:
        raise ValueError(f"{from_dir / 'go.mod'} declares no module path")

    files = list_module_files(from_dir, exclude)
    dest = src_root / parsed.module_path
    dest.mkdir(parents=True, exist_ok=True)

    for mf in files:
        out = dest / mf.rel
        out.parent.mkdir(parents=True, exist_ok=True)
        # shutil.copyfile preserves permissions; we want to strip the execute bit
        # while copying the contents to mirror os.OpenFile(..., 0o644).
        with Path(mf.abs).open("rb") as src_f, out.open("wb") as dst_f:
            shutil.copyfileobj(src_f, dst_f)
        out.chmod(0o644)


if __name__ == "__main__":
    try:
        export_module(sys.argv[1], sys.argv[2], sys.argv[3:])
    except Exception as exc:  # noqa: BLE001 - single top-level error path
        print(f"gomodproxy: {exc}", file=sys.stderr)
        sys.exit(1)
