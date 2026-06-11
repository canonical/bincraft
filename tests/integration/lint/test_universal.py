# Copyright 2026 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify it
# under the terms of the GNU General Public License version 3, as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful, but WITHOUT
# ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
# SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
# See the GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License along
# with this program.  If not, see <http://www.gnu.org/licenses/>.
"""Tests for the universal policy linter."""

from pathlib import Path

import pytest
from bincraft.lint.universal import UniversalPolicyLinter, _UniversalLintCodes
from craft_application.lint import LintContext, LinterIssue, Severity

CASE_DIR = Path(__file__).parent / "data" / "universal"


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "non-symlink-bin": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message="Packages must not create files matching '/bin'. Install packages to '/usr/bin' instead, or delete '/bin'.",
                    severity=Severity.WARNING,
                    filename="/bin",
                )
            },
            "symlink-bin": set(),
        }.items()
    ],
)
def test_lint_base_dir_symlinks(case: str, expected: set[LinterIssue]) -> None:
    art_dir = CASE_DIR / "base_dir_symlinks" / case
    lints = UniversalPolicyLinter._lint_base_dir_symlinks(art_dir)
    assert set(lints) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "proper-relative-symlink": set(),
            "proper-absolute-symlink": set(),
            "wrong-target": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI102,
                    message="'/bin' must either be absent or a symlink to '/usr/bin'.",
                    severity=Severity.WARNING,
                    filename="/bin",
                ),
            },
        }.items()
    ],
)
def test_lint_base_dir_improper_symlinks(case: str, expected: set[LinterIssue]) -> None:
    art_dir = CASE_DIR / "base_dir_improper_symlinks" / case
    lints = UniversalPolicyLinter._lint_base_dir_improper_symlinks(art_dir)
    assert set(lints) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "one-wrong": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI201,
                    message="Packages must not create executable files outside of '/usr/bin', '/usr/libexec', or '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/etc/conftool",
                ),
            },
            "two-wrong": {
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
        }.items()
    ],
)
def test_lint_bin_dir_has_all_executables(
    case: str, expected: set[LinterIssue]
) -> None:
    art_dir = CASE_DIR / "bin_dir_has_all_executables" / case
    lints = UniversalPolicyLinter._lint_bin_dir_has_all_executables(art_dir)
    assert set(lints) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "one-duplicate": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
            },
            "one-file-two-locations": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/libexec/foobar' and '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
            },
            "two-duplicates": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/libexec/foobar' and '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'bar' also found in: '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/bar",
                ),
            },
        }.items()
    ],
)
def test_lint_bin_dir_duplicates(case: str, expected: set[LinterIssue]) -> None:
    art_dir = CASE_DIR / "bin_dir_duplicates" / case
    lints = UniversalPolicyLinter._lint_bin_dir_duplicates(art_dir)
    assert set(lints) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "non-exec-in-bin": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI203,
                    message="Files under '/usr/bin' must be executables.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo.docs",
                ),
            },
            "non-exec-in-libexec": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI203,
                    message="Files under '/usr/libexec' must be executables.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/foobar/foo.docs",
                ),
            },
        }.items()
    ],
)
def test_lint_bin_dir_only_executables(case: str, expected: set[LinterIssue]) -> None:
    art_dir = CASE_DIR / "bin_dir_only_executables" / case
    lints = UniversalPolicyLinter._lint_bin_dir_only_executables(art_dir)
    assert set(lints) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "subdir-in-bin": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI204,
                    message="Subdirectories within '/usr/bin' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
            },
            "libexec-ok": set(),
            "multiple": {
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
        }.items()
    ],
)
def test_lint_bin_dir_no_subdirs(case: str, expected: set[LinterIssue]) -> None:
    art_dir = CASE_DIR / "bin_dir_no_subdirs" / case
    lints = UniversalPolicyLinter._lint_bin_dir_no_subdirs(art_dir)
    assert set(lints) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "one-symlink-in-libexec": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI205,
                    message="Symlinks within '/usr/libexec' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/foolink",
                ),
            },
            "two-symlinks-in-libexec": {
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
            "bin-sbin-ok": set(),
        }.items()
    ],
)
def test_lint_bin_dir_no_symlinks_allowed(
    case: str, expected: set[LinterIssue]
) -> None:
    art_dir = CASE_DIR / "bin_dir_no_symlinks_allowed" / case
    lints = UniversalPolicyLinter._lint_bin_dir_no_symlinks_allowed(art_dir)
    assert set(lints) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "uni101-uni201": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message="Packages must not create files matching '/sbin'. Install packages to '/usr/sbin' instead, or delete '/sbin'.",
                    severity=Severity.WARNING,
                    filename="/sbin",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI201,
                    message="Packages must not create executable files outside of '/usr/bin', '/usr/libexec', or '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/etc/init",
                ),
            },
            "uni202-uni203": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'foo' also found in: '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI203,
                    message="Files under '/usr/bin' must be executables.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/foo.conf",
                ),
            },
            "uni204-uni205": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI204,
                    message="Subdirectories within '/usr/bin' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/tools",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI205,
                    message="Symlinks within '/usr/libexec' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/pkg/link",
                ),
            },
            "kitchen-sink": {
                LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message="Packages must not create files matching '/sbin'. Install packages to '/usr/sbin' instead, or delete '/sbin'.",
                    severity=Severity.WARNING,
                    filename="/sbin",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI102,
                    message="'/bin' must either be absent or a symlink to '/usr/bin'.",
                    severity=Severity.WARNING,
                    filename="/bin",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI201,
                    message="Packages must not create executable files outside of '/usr/bin', '/usr/libexec', or '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/etc/init",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI202,
                    message="Duplicate executable 'bar' also found in: '/usr/sbin'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/bar",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI203,
                    message="Files under '/usr/sbin' must be executables.",
                    severity=Severity.WARNING,
                    filename="/usr/sbin/bar.conf",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI204,
                    message="Subdirectories within '/usr/sbin' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/sbin/admin",
                ),
                LinterIssue(
                    id=_UniversalLintCodes.UNI205,
                    message="Symlinks within '/usr/libexec' are forbidden.",
                    severity=Severity.WARNING,
                    filename="/usr/libexec/pkg/link",
                ),
            },
        }.items()
    ],
)
def test_run(case: str, expected: set[LinterIssue]) -> None:
    art_dir = CASE_DIR / "run" / case
    ctx = LintContext(project_dir=art_dir, artifact_dirs=[art_dir])
    linter = UniversalPolicyLinter()
    assert set(linter.run(ctx)) == expected
