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

"""Writing a module archive in the Go module proxy's zip format."""

from __future__ import annotations

import shutil
import zipfile
from pathlib import Path
from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from collections.abc import Sequence

    from bincraft.plugins.go.gomodproxy.zipselect import ModuleFile

# The h1: checksum a downstream `go` command computes from this zip is a hash
# of entry names and decompressed contents only (golang.org/x/mod/sumdb
# dirhash.Hash1); compression method and timestamps are not part of it, so
# they are free choices here. A fixed epoch is used purely so the proxy
# directory is itself byte-reproducible across runs.
_ZIP_EPOCH = (1980, 1, 1, 0, 0, 0)


def write_module_zip(
    dest: str | Path, mod_path: str, version: str, files: Sequence[ModuleFile]
) -> None:
    """Write the module archive.

    Entry names are prefixed with ``module@version`` as the proxy protocol
    requires.
    """
    dest = Path(dest)
    dest.parent.mkdir(parents=True, exist_ok=True)
    prefix = f"{mod_path}@{version}/"
    with zipfile.ZipFile(dest, "w", zipfile.ZIP_DEFLATED) as zf:
        for mf in files:
            info = zipfile.ZipInfo(prefix + mf.rel, date_time=_ZIP_EPOCH)
            info.compress_type = zipfile.ZIP_DEFLATED
            with Path(mf.abs).open("rb") as src, zf.open(info, "w") as out:
                shutil.copyfileobj(src, out)
