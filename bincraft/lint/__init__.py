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

"""Linters for bincraft."""

from __future__ import annotations


from .python import PythonPostLinter, PythonPreLinter
from .universal import UniversalPolicyLinter
from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from craft_application.lint import AbstractLinter
    from craft_application.services import LinterService

_ALL_LINTERS: set[type[AbstractLinter]] = {
    UniversalPolicyLinter,
    PythonPreLinter,
    PythonPostLinter,
}


def register_linters(svc: LinterService) -> None:
    """Register bincraft's linters."""
    for linter in _ALL_LINTERS:
        svc.register(linter)


__all__ = [
    "register_linters",
]
