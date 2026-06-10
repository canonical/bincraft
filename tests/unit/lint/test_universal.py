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
"""Tests for the universal file policy linter."""

from pathlib import Path
from unittest.mock import Mock, call

import pytest
from bincraft.lint.universal import UniversalPolicyLinter, _UniversalLintCodes
from craft_application.lint import LintContext, LinterIssue, Severity
from pytest_mock import MockerFixture


@pytest.fixture
def artifact_dirs(tmp_path: Path) -> list[Path]:
    dirs = [tmp_path / "ad1", tmp_path / "ad2"]
    for d in dirs:
        d.mkdir()

    return dirs


@pytest.fixture
def ctx(tmp_path: Path, artifact_dirs: list[Path]) -> LintContext:
    return LintContext(project_dir=tmp_path, artifact_dirs=artifact_dirs)


@pytest.fixture
def mock_lints(mocker: MockerFixture) -> dict[str, Mock]:
    lint_methods = [m for m in dir(UniversalPolicyLinter) if m.startswith("_lint_")]
    return {m: mocker.patch.object(UniversalPolicyLinter, m) for m in lint_methods}


def test_all_linters_run(mock_lints: dict[str, Mock], ctx: LintContext) -> None:
    linter = UniversalPolicyLinter()

    list(linter.run(ctx))

    for name, lint in mock_lints.items():
        assert lint.called, f"{name} was not called"


def test_all_artifacts_checked(
    mock_lints: dict[str, Mock], ctx: LintContext, artifact_dirs: list[Path]
) -> None:
    linter = UniversalPolicyLinter()

    list(linter.run(ctx))

    for name, lint in mock_lints.items():
        assert lint.mock_calls == [
            call(artifact_dirs[0]),
            call().__iter__(),
            call(artifact_dirs[1]),
            call().__iter__(),
        ], f"{name} does not check all artifacts"


@pytest.mark.parametrize(
    ("dirs", "symlinks", "expected_lints"),
    [
        pytest.param(["usr/bin", "usr/sbin", "usr/libexec"], [], set(), id="happy"),
        pytest.param(
            ["bin"],
            [],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message="Packages must not create files matching '/bin'. Install packages to '/usr/bin' instead, or delete '/bin'.",
                    severity=Severity.WARNING,
                    filename="/bin",
                )
            },
            id="one",
        ),
        pytest.param(
            ["bin", "sbin"],
            [],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message="Packages must not create files matching '/bin'. Install packages to '/usr/bin' instead, or delete '/bin'.",
                    severity=Severity.WARNING,
                    filename="/bin",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message="Packages must not create files matching '/sbin'. Install packages to '/usr/sbin' instead, or delete '/sbin'.",
                    severity=Severity.WARNING,
                    filename="/sbin",
                ),
            },
            id="two",
        ),
        # This case is required as packages have no reason to supply these symlinks in the first place, even if
        # they are the correct symlinks today.
        pytest.param(
            ["bin"],
            [("bin", "usr/bin")],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message="Packages must not create files matching '/bin'. Install packages to '/usr/bin' instead, or delete '/bin'.",
                    severity=Severity.WARNING,
                    filename="/bin",
                )
            },
            id="lint-proper-symlinks",
        ),
    ],
)
def test_lint_base_dir_symlinks(
    tmp_path: Path,
    dirs: list[str],
    symlinks: list[tuple[str, str]],
    expected_lints: set[LinterIssue],
) -> None:
    for d in dirs:
        (tmp_path / d).mkdir(parents=True, exist_ok=True)

    for symlink in symlinks:
        src = tmp_path / symlink[0]
        target = tmp_path / symlink[1]
        target.parent.mkdir(parents=True, exist_ok=True)
        target.symlink_to(src)

    lints = UniversalPolicyLinter._lint_base_dir_symlinks(tmp_path)

    assert set(lints) == expected_lints


@pytest.mark.parametrize(
    ("files", "executables", "expected_lints"),
    [
        pytest.param(["usr/bin/foo", "etc/conf"], ["usr/bin/foo"], set(), id="happy"),
        pytest.param(
            ["usr/bin/foo", "etc/conftool"],
            ["usr/bin/foo", "etc/conftool"],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI201,
                    message="Packages must not create executable files outside of '/usr/bin', '/usr/libexec', or '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/etc/conftool",
                ),
            },
            id="one",
        ),
        pytest.param(
            [
                "usr/bin/foo",
                "usr/sbin/adm-foo",
                "etc/conftool",
                "opt/logger",
                "var/log/foo.log",
            ],
            ["usr/bin/foo", "usr/sbin/adm-foo", "etc/conftool", "opt/logger"],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI201,
                    message="Packages must not create executable files outside of '/usr/bin', '/usr/libexec', or '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/etc/conftool",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI201,
                    message="Packages must not create executable files outside of '/usr/bin', '/usr/libexec', or '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/opt/logger",
                ),
            },
            id="complex",
        ),
    ],
)
def test_lint_bin_dir_has_all_executables(
    tmp_path: Path,
    files: list[str],
    executables: list[str],
    expected_lints: set[LinterIssue],
) -> None:
    for file in files:
        (tmp_path / file).parent.mkdir(parents=True, exist_ok=True)
        (tmp_path / file).touch()

    for exe in executables:
        file = tmp_path / exe
        file.chmod(file.stat().st_mode | 0o111)

    lints = UniversalPolicyLinter._lint_bin_dir_has_all_executables(tmp_path)

    assert set(lints) == expected_lints


@pytest.mark.parametrize(
    ("files", "expected_lints"),
    [
        pytest.param(["usr/bin/foo", "usr/sbin/adm-foo"], set(), id="happy"),
        pytest.param(
            ["usr/bin/foo", "usr/sbin/foo"],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/bin'.",
                    severity=Severity.WARNING,
                    filename="/usr/sbin/foo",
                ),
            },
            id="one",
        ),
        pytest.param(
            ["usr/bin/foo", "usr/sbin/foo", "usr/libexec/foobar/foo"],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/libexec/foobar' and '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/bin' and '/usr/libexec/foobar'.",
                    severity=Severity.WARNING,
                    filename="/usr/sbin/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/bin' and '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/foobar/foo",
                ),
            },
            id="two",
        ),
        pytest.param(
            [
                "usr/bin/foo",
                "usr/sbin/foo",
                "usr/libexec/foobar/foo",
                "usr/bin/bar",
                "usr/sbin/bar",
            ],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/libexec/foobar' and '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/bin' and '/usr/libexec/foobar'.",
                    severity=Severity.WARNING,
                    filename="/usr/sbin/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/bin' and '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/foobar/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'bar' also found in: '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/bar",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'bar' also found in: '/usr/bin'.",
                    severity=Severity.WARNING,
                    filename="/usr/sbin/bar",
                ),
            },
            id="complex",
        ),
    ],
)
def test_lint_bin_dir_duplicates(
    tmp_path: Path, files: list[str], expected_lints: set[LinterIssue]
) -> None:
    for file in files:
        (tmp_path / file).parent.mkdir(parents=True, exist_ok=True)
        (tmp_path / file).touch()

    lints = UniversalPolicyLinter._lint_bin_dir_duplicates(tmp_path)

    assert set(lints) == expected_lints


@pytest.mark.parametrize(
    ("files", "executables", "expected_lints"),
    [
        pytest.param(["usr/bin/foo", "etc/conf"], ["usr/bin/foo"], set(), id="happy"),
        pytest.param(
            ["usr/bin/foo", "usr/bin/foo.docs"],
            ["usr/bin/foo"],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI203,
                    message="Files under '/usr/bin' must be executables.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo.docs",
                ),
            },
            id="one",
        ),
        pytest.param(
            ["usr/libexec/foobar/foo", "usr/libexec/foobar/foo.docs"],
            ["usr/libexec/foobar/foo"],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI203,
                    message="Files under '/usr/libexec' must be executables.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/foobar/foo.docs",
                ),
            },
            id="nested",
        ),
    ],
)
def test_lint_bin_dir_only_executables(
    tmp_path: Path,
    files: list[str],
    executables: list[str],
    expected_lints: set[LinterIssue],
) -> None:
    for file in files:
        (tmp_path / file).parent.mkdir(parents=True, exist_ok=True)
        (tmp_path / file).touch()

    for exe in executables:
        file = tmp_path / exe
        file.chmod(file.stat().st_mode | 0o111)

    lints = UniversalPolicyLinter._lint_bin_dir_only_executables(tmp_path)

    assert set(lints) == expected_lints


@pytest.mark.parametrize(
    ("files", "expected_lints"),
    [
        pytest.param(["usr/bin/foo"], set(), id="happy"),
        pytest.param(
            ["usr/bin/foo/bar"],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI204,
                    message="Subdirectories within '/usr/bin' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                )
            },
            id="one",
        ),
        pytest.param(["usr/libexec/foobar/foo"], set(), id="skip-libexec"),
        pytest.param(
            [
                "usr/bin/foo/bar",
                "usr/sbin/baz/qux",
                "usr/bin/cat",
                "usr/libexec/foobar/priv-foobar",
            ],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI204,
                    message="Subdirectories within '/usr/bin' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI204,
                    message="Subdirectories within '/usr/sbin' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/sbin/baz",
                ),
            },
            id="complex",
        ),
    ],
)
def test_lint_bin_dir_no_subdirs(
    tmp_path: Path, files: list[str], expected_lints: set[LinterIssue]
) -> None:
    for file in files:
        (tmp_path / file).parent.mkdir(parents=True, exist_ok=True)
        (tmp_path / file).touch()

    lints = UniversalPolicyLinter._lint_bin_dir_no_subdirs(tmp_path)

    assert set(lints) == expected_lints


@pytest.mark.parametrize(
    ("files", "symlinks", "expected_lints"),
    [
        pytest.param(["usr/libexec/foo"], [], set(), id="happy"),
        pytest.param(
            ["usr/libexec/foo"],
            [("usr/libexec/foo", "usr/libexec/foolink")],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI205,
                    message="Symlinks within '/usr/libexec' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/foolink",
                )
            },
            id="one",
        ),
        pytest.param(
            ["usr/libexec/foo", "usr/bin/bar"],
            [
                ("usr/libexec/foo", "usr/libexec/foolink"),
                ("usr/bin/bar", "usr/libexec/barlink"),
            ],
            {
                LinterIssue(
                    id=_UniversalLintCodes.UNI205,
                    message="Symlinks within '/usr/libexec' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/foolink",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI205,
                    message="Symlinks within '/usr/libexec' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/barlink",
                ),
            },
            id="two",
        ),
        pytest.param(
            ["usr/bin/foo", "usr/sbin/bar"],
            [("usr/bin/foo", "usr/bin/foolink"), ("usr/sbin/bar", "usr/sbin/barlink")],
            set(),
            id="skip-bin-and-sbin",
        ),
    ],
)
def test_lint_bin_dir_no_symlinks_allowed(
    tmp_path: Path,
    files: list[str],
    symlinks: list[tuple[str, str]],
    expected_lints: set[LinterIssue],
) -> None:
    for file in files:
        (tmp_path / file).parent.mkdir(parents=True, exist_ok=True)
        (tmp_path / file).touch()

    for symlink in symlinks:
        src = tmp_path / symlink[0]
        target = tmp_path / symlink[1]
        target.parent.mkdir(parents=True, exist_ok=True)
        target.symlink_to(src)

    lints = UniversalPolicyLinter._lint_bin_dir_no_symlinks_allowed(tmp_path)

    assert set(lints) == expected_lints


def test_build_bad_file(tmp_path: Path) -> None:
    result = UniversalPolicyLinter._build_bad_file(
        tmp_path / "artifact/foo/bar/baz", tmp_path / "artifact"
    )
    assert result == "/foo/bar/baz"
