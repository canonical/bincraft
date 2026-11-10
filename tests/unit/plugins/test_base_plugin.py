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
"""Unit tests for the Bincraft base plugin."""

import pathlib

from bincraft import models
from bincraft.plugins import BincraftPlugin


class _Plugin(BincraftPlugin):
    calls: list = []

    @classmethod
    def get_slices(cls, primed_files, part_name, *, is_multi_part):
        cls.calls.append((primed_files, part_name, is_multi_part))
        return {"bins": models.Slice(contents={"/usr/bin/tool": None})}


def test_slices_from_build_default_to_slices(tmp_path):
    primed = {pathlib.Path("usr/bin/tool")}

    slices = _Plugin.get_slices_from_build(
        primed, "my-part", is_multi_part=True, build_dir=tmp_path
    )

    assert list(slices) == ["bins"]
    assert _Plugin.calls == [(primed, "my-part", True)]
