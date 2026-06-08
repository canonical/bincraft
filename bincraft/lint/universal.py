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

"""The artifact linter."""

import enum
from collections.abc import Iterable
from pathlib import Path

from craft_application.lint import (
    AbstractLinter,
    LintContext,
    LinterIssue,
    Severity,
    Stage,
)
from typing_extensions import override

from bincraft.utils import StrEnum

_SYMLINK_BASE_DIRS = {"/bin", "/lib", "/lib*", "/sbin"}


class _UniversalLintCodes(StrEnum):
    UNI101 = enum.auto()


class UniversalPolicyLinter(AbstractLinter):
    """The universal linter enforces the universal hierarchy policies."""

    name = "universal"
    stage = Stage.POST

    @override
    def run(self, ctx: LintContext) -> Iterable[LinterIssue]:
        """Run the linter."""
        for artifact_dir in ctx.artifact_dirs:
            yield from self._lint_symlink_base_dirs(artifact_dir)

    @classmethod
    def _lint_symlink_base_dirs(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        for base_dir_pat in _SYMLINK_BASE_DIRS:
            for file in artifact_dir.glob(base_dir_pat):
                yield LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message=f"Packages must not install files directly into {base_dir_pat!r}. This file should be installed to '/usr{base_dir_pat}' instead.",
                    severity=Severity.ERROR,
                    filename=str(file),
                )
