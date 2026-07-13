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

"""Bincraft linter service."""

from __future__ import annotations

from pathlib import Path

import craft_application.services
from craft_application import errors
from craft_application.lint import IgnoreConfig, LintContext, Severity, Stage
from craft_cli import emit


class LinterService(craft_application.services.LinterService):
    """Bincraft linter service."""

    def pre(
        self,
        artifact_dirs: list[Path] | None = None,
        *,
        ignores: IgnoreConfig | None = None,
    ) -> None:
        """Run pre linters."""
        try:
            project_dir = (
                self._services.get("project").resolve_project_file_path().parent
            )
        except errors.ProjectFileMissingError:
            return
        self._run_stage(
            stage=Stage.PRE,
            project_dir=project_dir,
            artifact_dirs=artifact_dirs or [],
            ignores=ignores or {},
        )

    def post(
        self, artifact_dirs: list[Path], *, ignores: IgnoreConfig | None = None
    ) -> None:
        """Run post linters."""
        try:
            project_dir = (
                self._services.get("project").resolve_project_file_path().parent
            )
        except errors.ProjectFileMissingError:
            project_dir = Path()
        self._run_stage(
            stage=Stage.POST,
            project_dir=project_dir,
            artifact_dirs=artifact_dirs,
            ignores=ignores or {},
        )

    def _run_stage(
        self,
        stage: Stage,
        project_dir: Path,
        artifact_dirs: list[Path],
        ignores: IgnoreConfig,
    ) -> None:
        try:
            project = self._project
        except errors.ProjectFileMissingError:
            project = None

        ctx = LintContext(
            project_dir=project_dir, artifact_dirs=artifact_dirs, project=project
        )
        self.load_ignore_config(project_dir, ignores)

        issues = list(self.run(stage, ctx))

        if not issues:
            return

        emit.progress("Lint results:", permanent=True)
        # Sort issues by origin, then ID, then message
        sorted_issues = sorted(issues, key=lambda i: i.filename + i.id + i.message)
        for issue in sorted_issues:
            location = f" {issue.filename}: " if issue.filename else ""
            emit.progress(
                f"  {location}[{issue.id.upper()}] {issue.message} ({issue.severity.name.capitalize()})",
                permanent=True,
            )

        if self.get_highest_severity() == Severity.ERROR:
            emit.message("Errors found while linting.")
            return

        emit.message("Possible issues found while linting.")
