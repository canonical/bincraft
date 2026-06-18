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

"""Bincraft's lint command."""

from __future__ import annotations

import argparse
import sys
import tarfile
import tempfile
from dataclasses import dataclass
from pathlib import Path
from typing import cast

from craft_application.commands import AppCommand
from craft_application.lint import (
    IgnoreConfig,
    IgnoreSpec,
    LintContext,
    Severity,
    Stage,
)
from craft_cli import emit
from typing_extensions import Self, override


@dataclass
class _CliIgnore:
    linter: str
    code: str
    glob: str | None

    @classmethod
    def from_str(cls, rule: str) -> Self:
        linter, sep, remainder = rule.partition(":")
        if sep != ":":
            raise argparse.ArgumentTypeError(
                "Lint ignore rules must be in the form of 'linter:id' or 'linter:id=glob'"
            )

        if not linter or not remainder:
            raise argparse.ArgumentTypeError(
                "Lint ignore rules must provide a linter name and linter rule to ignore."
            )

        code, sep, glob = remainder.partition("=")
        if sep == "=" and (not code or not glob):
            raise argparse.ArgumentTypeError(
                "Lint ignore glob rules must be in the form of 'linter:id=glob'."
            )

        return cls(linter, code, glob or None)


class LintCommand(AppCommand):
    """Lint a Bincraft output."""

    name = "lint"
    help_msg = "Run linters against the project or a packed artifact"
    overview = "Run linters against the project or a packed artifact"

    @override
    def fill_parser(self, parser: argparse.ArgumentParser) -> None:
        parser.add_argument(
            "--artifact",
            type=Path,
            metavar="ARTIFACT",
            help="Path to a packed artifact to lint with post-linters.",
        )

        parser.add_argument(
            "--ignore",
            type=_CliIgnore.from_str,
            action="append",
            default=[],
            metavar="RULE",
            dest="ignores",
            help=(
                "Ignore linter rule in the form of 'linter:id' (ignore id everywhere) or "
                "'linter:id=glob' (ignore id when filename matches glob). May repeat."
            ),
        )

    @override
    def run(self, parsed_args: argparse.Namespace) -> int:
        emit.warning(f"The {self.name} command is experimental and subject to change.")
        ignore_config = self._parse_ignore_config(parsed_args.ignores)
        project_dir = self._services.get("project").resolve_project_file_path().parent

        # Only optional for "PRE" lints, but we only have "POST" lints right now.
        if parsed_args.artifact is None:
            return 0

        artifact = cast("Path", parsed_args.artifact)
        if not artifact.exists() or not artifact.is_file():
            raise FileNotFoundError(f"Artifact '{artifact}' does not exist.")

        if not tarfile.is_tarfile(artifact):
            raise ValueError(f"'{artifact}' is not a valid artifact file.")

        with tempfile.TemporaryDirectory(prefix=f"{self._app.name}-lint-") as tmp_dir:
            tmp_path = Path(tmp_dir)

            with tarfile.open(artifact) as tar:
                if sys.version_info >= (3, 12):
                    tar.extractall(tmp_path, filter="data")
                else:
                    tar.extractall(tmp_path)

            artifact_dirs = [tmp_path]
            return self._run_stage(
                stage=Stage.POST,
                project_dir=project_dir,
                artifact_dirs=artifact_dirs,
                ignores=ignore_config,
            )

    @staticmethod
    def _parse_ignore_config(ignores: list[_CliIgnore]) -> IgnoreConfig:
        config: IgnoreConfig = {}

        for ignore in ignores:
            spec = config.setdefault(
                ignore.linter, IgnoreSpec(ids=set(), by_filename={})
            )
            if ignore.code == "*":
                spec.ids = "*"
                spec.by_filename.clear()
                continue
            if spec.ids == "*":
                continue
            if ignore.glob is None:
                cast("set[str]", spec.ids).add(ignore.code)
            else:
                spec.by_filename.setdefault(ignore.code, set()).add(ignore.glob)

        return config

    def _run_stage(
        self,
        stage: Stage,
        project_dir: Path,
        artifact_dirs: list[Path],
        ignores: IgnoreConfig,
    ) -> int:
        ctx = LintContext(project_dir=project_dir, artifact_dirs=artifact_dirs)
        linter_svc = self._services.get("linter")
        linter_svc.load_ignore_config(project_dir, ignores)

        issues = list(linter_svc.run(stage, ctx))

        if not issues:
            return 0

        emit.progress("Lint results:", permanent=True)
        # Sort issues by origin, then ID, then message
        sorted_issues = sorted(issues, key=lambda i: i.filename + i.id + i.message)
        for issue in sorted_issues:
            location = f" {issue.filename}: " if issue.filename else ""
            emit.progress(
                f"  {location}[{issue.id.upper()}] {issue.message} ({issue.severity.name.capitalize()})",
                permanent=True,
            )

        if linter_svc.get_highest_severity() == Severity.ERROR:
            emit.message("Errors found while linting.")
            return 2

        emit.message("Possible issues found while linting.")
        return 0
