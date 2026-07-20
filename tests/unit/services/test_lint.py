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
"""Tests for bincraft's lint service."""

from pathlib import Path
from unittest.mock import MagicMock, call

import pytest
from bincraft.services.lint import LinterService
from craft_application.errors import ProjectFileMissingError
from craft_application.lint import LinterIssue, Severity, Stage
from craft_cli.pytest_plugin import RecordingEmitter
from pytest_mock import MockerFixture


@pytest.fixture
def lint_service() -> LinterService:
    return LinterService(app=MagicMock(), services=MagicMock())


def _make_issue(
    code: str = "test-id",
    message: str = "test message",
    severity: Severity = Severity.WARNING,
    filename: str = "",
) -> LinterIssue:
    return LinterIssue(id=code, message=message, severity=severity, filename=filename)


def test_pre_resolves_project_and_runs_stage(
    lint_service: LinterService,
    tmp_path: Path,
    mocker: MockerFixture,
) -> None:
    mock_project_svc = lint_service._services.get("project")
    mocker.patch.object(
        mock_project_svc,
        "resolve_project_file_path",
        return_value=tmp_path / "bincraft.yaml",
    )
    mock_run_stage = mocker.patch.object(lint_service, "_run_stage")

    lint_service.pre([tmp_path])

    mock_run_stage.assert_called_once_with(
        stage=Stage.PRE,
        project_dir=tmp_path,
        artifact_dirs=[tmp_path],
        ignores={},
    )


def test_pre_handles_project_file_missing_gracefully(
    lint_service: LinterService,
    mocker: MockerFixture,
) -> None:
    mock_project_svc = lint_service._services.get("project")
    mocker.patch.object(
        mock_project_svc,
        "resolve_project_file_path",
        side_effect=ProjectFileMissingError("Project file is missing."),
    )
    mock_run_stage = mocker.patch.object(lint_service, "_run_stage")

    lint_service.pre()

    mock_run_stage.assert_not_called()


def test_run_stage_no_output_when_no_issues(
    lint_service: LinterService,
    tmp_path: Path,
    mocker: MockerFixture,
    emitter: RecordingEmitter,
) -> None:
    mocker.patch.object(lint_service, "run", return_value=iter([]))

    lint_service._run_stage(
        stage=Stage.POST,
        project_dir=tmp_path,
        artifact_dirs=[],
        ignores={},
    )

    emitter.assert_interactions([])


def test_run_stage_emits_errors_message_on_error_severity(
    lint_service: LinterService,
    tmp_path: Path,
    mocker: MockerFixture,
    emitter: RecordingEmitter,
) -> None:
    mocker.patch.object(
        lint_service, "run", return_value=iter([_make_issue(severity=Severity.ERROR)])
    )
    mocker.patch.object(
        lint_service, "get_highest_severity", return_value=Severity.ERROR
    )

    lint_service._run_stage(
        stage=Stage.POST,
        project_dir=tmp_path,
        artifact_dirs=[],
        ignores={},
    )

    emitter.assert_message("Errors found while linting.")


def test_run_stage_emits_possible_issues_on_non_error_severity(
    lint_service: LinterService,
    tmp_path: Path,
    mocker: MockerFixture,
    emitter: RecordingEmitter,
) -> None:
    mocker.patch.object(
        lint_service, "run", return_value=iter([_make_issue(severity=Severity.WARNING)])
    )
    mocker.patch.object(
        lint_service, "get_highest_severity", return_value=Severity.WARNING
    )

    lint_service._run_stage(
        stage=Stage.POST,
        project_dir=tmp_path,
        artifact_dirs=[],
        ignores={},
    )

    emitter.assert_message("Possible issues found while linting.")


def test_run_stage_formats_issue_with_filename(
    lint_service: LinterService,
    tmp_path: Path,
    mocker: MockerFixture,
    emitter: RecordingEmitter,
) -> None:
    issue = _make_issue(
        code="my-id",
        message="something wrong",
        severity=Severity.WARNING,
        filename="foo.bin",
    )
    mocker.patch.object(lint_service, "run", return_value=iter([issue]))
    mocker.patch.object(
        lint_service, "get_highest_severity", return_value=Severity.WARNING
    )

    lint_service._run_stage(
        stage=Stage.POST,
        project_dir=tmp_path,
        artifact_dirs=[],
        ignores={},
    )

    emitter.assert_progress(
        "   foo.bin: [MY-ID] something wrong (Warning)", permanent=True
    )


def test_run_stage_formats_issue_without_filename(
    lint_service: LinterService,
    tmp_path: Path,
    mocker: MockerFixture,
    emitter: RecordingEmitter,
) -> None:
    issue = _make_issue(
        code="my-id", message="something wrong", severity=Severity.ERROR, filename=""
    )
    mocker.patch.object(lint_service, "run", return_value=iter([issue]))
    mocker.patch.object(
        lint_service, "get_highest_severity", return_value=Severity.ERROR
    )

    lint_service._run_stage(
        stage=Stage.POST,
        project_dir=tmp_path,
        artifact_dirs=[],
        ignores={},
    )

    emitter.assert_progress("  [MY-ID] something wrong (Error)", permanent=True)


def test_run_stage_sorts_issues_by_filename_id_message(
    lint_service: LinterService,
    tmp_path: Path,
    mocker: MockerFixture,
    emitter: RecordingEmitter,
) -> None:
    # Supply issues in non-sorted order to verify sorting is applied.
    issues = [
        _make_issue(code="z-id", message="z-msg", filename="b.bin"),
        _make_issue(code="a-id", message="a-msg", filename="z.bin"),
        _make_issue(code="m-id", message="m-msg", filename="a.bin"),
    ]
    mocker.patch.object(lint_service, "run", return_value=iter(issues))
    mocker.patch.object(
        lint_service, "get_highest_severity", return_value=Severity.WARNING
    )

    lint_service._run_stage(
        stage=Stage.POST,
        project_dir=tmp_path,
        artifact_dirs=[],
        ignores={},
    )

    emitter.assert_interactions(
        [
            call("progress", "   a.bin: [M-ID] m-msg (Warning)", permanent=True),
            call("progress", "   b.bin: [Z-ID] z-msg (Warning)", permanent=True),
            call("progress", "   z.bin: [A-ID] a-msg (Warning)", permanent=True),
        ]
    )
