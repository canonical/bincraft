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

"""Module proxy path escaping (the ``@v`` directory layout's case encoding)."""

from __future__ import annotations


def escape(path: str) -> str:
    """Apply the module proxy's case encoding to a module path or version.

    An upper-case ASCII letter becomes an exclamation mark followed by its
    lower-case form, so that module paths survive case-insensitive
    filesystems. Matches ``golang.org/x/mod/module.EscapePath``.
    """
    if path.lower() == path:
        return path
    return "".join(f"!{chr(ord(c) + 32)}" if "A" <= c <= "Z" else c for c in path)
