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
"""Tests for the Python policy linters."""

import zipfile
from pathlib import Path

import pytest
from bincraft.lint.python import (
    PythonPostLinter,
    PythonPreLinter,
    _is_python_project,
    _PythonLintCodes,
)
from bincraft.models import SourceProject
from craft_application.lint import LintContext, LinterIssue, Severity
from pytest_mock import MockerFixture

CASE_DIR = Path(__file__).parent / "data" / "python"
PRE_DIR = CASE_DIR / "projects"
POST_DIR = CASE_DIR / "artifacts"
PROJECT_FILE = "bincraft.yaml"


def load_project(case_dir: Path) -> SourceProject:
    return SourceProject.from_yaml_file(case_dir / PROJECT_FILE)


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "no-prefix": {
                LinterIssue(
                    id=_PythonLintCodes.PYT101,
                    message="Python package names must be prefixed with 'py-'.",
                    severity=Severity.WARNING,
                    filename=PROJECT_FILE,
                )
            },
            "wrong-prefix": {
                LinterIssue(
                    id=_PythonLintCodes.PYT101,
                    message="Python package names must be prefixed with 'py-'.",
                    severity=Severity.WARNING,
                    filename=PROJECT_FILE,
                )
            },
        }.items()
    ],
)
def test_lint_name_has_py_prefix(case: str, expected: set[LinterIssue]) -> None:
    case_dir = PRE_DIR / "name_has_py_prefix" / case
    project = load_project(case_dir)
    assert set(PythonPreLinter._lint_name_has_py_prefix(project)) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "egg-file": {
                LinterIssue(
                    id=_PythonLintCodes.PYT301,
                    message="Egg format files are not permitted, use sdists or wheels instead.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/foo-1.0.egg",
                )
            },
            "egg-link": {
                LinterIssue(
                    id=_PythonLintCodes.PYT301,
                    message="Egg format files are not permitted, use sdists or wheels instead.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/foo.egg-link",
                )
            },
        }.items()
    ],
)
def test_lint_no_egg_files(case: str, expected: set[LinterIssue]) -> None:
    art_dir = POST_DIR / "no_egg_files" / case
    issues = PythonPostLinter._lint_no_egg_files(art_dir)
    assert set(issues) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "pycache-dir": {
                LinterIssue(
                    id=_PythonLintCodes.PYT306,
                    message="'__pycache__' directories must not be present.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/__pycache__",
                )
            },
            "stray-pyc": {
                LinterIssue(
                    id=_PythonLintCodes.PYT306,
                    message="Compiled bytecode files must not be present.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/foo.pyc",
                )
            },
            "both": {
                LinterIssue(
                    id=_PythonLintCodes.PYT306,
                    message="'__pycache__' directories must not be present.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/__pycache__",
                ),
                LinterIssue(
                    id=_PythonLintCodes.PYT306,
                    message="Compiled bytecode files must not be present.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/foo.pyc",
                ),
            },
        }.items()
    ],
)
def test_lint_no_bytecode(case: str, expected: set[LinterIssue]) -> None:
    art_dir = POST_DIR / "no_bytecode" / case
    assert set(PythonPostLinter._lint_no_bytecode(art_dir)) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "no-python-scripts": set(),
            "wrong-interpreter": {
                LinterIssue(
                    id=_PythonLintCodes.PYT305,
                    message="Python console script shebangs must be '#!/usr/bin/python3'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/my-tool",
                )
            },
            "env-python": {
                LinterIssue(
                    id=_PythonLintCodes.PYT305,
                    message="Python console script shebangs must be '#!/usr/bin/python3'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/my-tool",
                )
            },
        }.items()
    ],
)
def test_lint_console_script_shebangs(case: str, expected: set[LinterIssue]) -> None:
    art_dir = POST_DIR / "console_script_shebangs" / case
    assert set(PythonPostLinter._lint_console_script_shebangs(art_dir)) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "happy": set(),
            "no-packages-dir": set(),
            "versioned-dist-packages": {
                LinterIssue(
                    id=_PythonLintCodes.PYT302,
                    message="Public Python 3 modules must be installed to '/usr/lib/python3/dist-packages'.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3.12/dist-packages",
                )
            },
            "site-packages": {
                LinterIssue(
                    id=_PythonLintCodes.PYT302,
                    message="Public Python 3 modules must be installed to '/usr/lib/python3/dist-packages'.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3.12/site-packages",
                )
            },
        }.items()
    ],
)
def test_lint_public_module_paths(case: str, expected: set[LinterIssue]) -> None:
    art_dir = POST_DIR / "public_module_paths" / case
    issues = PythonPostLinter._lint_public_module_paths(art_dir)
    assert set(issues) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "no-dir": set(),
            "has-so-files": set(),
            "mixed": set(),
            "no-so-files": {
                LinterIssue(
                    id=_PythonLintCodes.PYT303,
                    message="Architecture-independent private modules must be installed to '/usr/share/py-foo', not '/usr/lib/py-foo'.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/py-foo",
                )
            },
        }.items()
    ],
)
def test_lint_private_arch_dependent_module_paths(
    case: str, expected: set[LinterIssue]
) -> None:
    art_dir = POST_DIR / "private_arch_dependent_module_paths" / case
    project = SourceProject.model_validate(
        {
            "name": "py-foo",
            "version": "0.1",
            "base": "ubuntu@24.04",
            "summary": "Test",
            "description": "Test",
            "platforms": {"amd64": None},
            "parts": {"part": {"plugin": "python", "source": "."}},
        }
    )
    issues = PythonPostLinter._lint_private_arch_dependent_module_paths(
        art_dir, project
    )
    assert set(issues) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param(case, expected, id=case)
        for case, expected in {
            "no-dir": set(),
            "happy": set(),
            "so-in-share": {
                LinterIssue(
                    id=_PythonLintCodes.PYT304,
                    message="Architecture-dependent files must be installed to '/usr/lib/py-foo', not '/usr/share/py-foo'.",
                    severity=Severity.WARNING,
                    filename="/usr/share/py-foo/foo.so",
                )
            },
        }.items()
    ],
)
def test_lint_private_arch_independent_module_paths(
    case: str, expected: set[LinterIssue]
) -> None:
    art_dir = POST_DIR / "private_arch_independent_module_paths" / case
    project = SourceProject.model_validate(
        {
            "name": "py-foo",
            "version": "0.1",
            "base": "ubuntu@24.04",
            "summary": "Test",
            "description": "Test",
            "platforms": {"amd64": None},
            "parts": {"part": {"plugin": "python", "source": "."}},
        }
    )
    issues = PythonPostLinter._lint_private_arch_independent_module_paths(
        art_dir, project
    )
    assert set(issues) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param("happy", set(), id="happy"),
        pytest.param(
            "pyt301",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT301,
                    message="Egg format files are not permitted, use sdists or wheels instead.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/foo-1.0.egg",
                )
            },
            id="pyt301",
        ),
        pytest.param(
            "pyt302",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT302,
                    message="Public Python 3 modules must be installed to '/usr/lib/python3/dist-packages'.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3.12/dist-packages",
                )
            },
            id="pyt302",
        ),
        pytest.param(
            "pyt303",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT303,
                    message="Architecture-independent private modules must be installed to '/usr/share/py-foo', not '/usr/lib/py-foo'.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/py-foo",
                )
            },
            id="pyt303",
        ),
        pytest.param(
            "pyt304",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT304,
                    message="Architecture-dependent files must be installed to '/usr/lib/py-foo', not '/usr/share/py-foo'.",
                    severity=Severity.WARNING,
                    filename="/usr/share/py-foo/foo.so",
                )
            },
            id="pyt304",
        ),
        pytest.param(
            "kitchen-sink",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT301,
                    message="Egg format files are not permitted, use sdists or wheels instead.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/foo-1.0.egg",
                ),
                LinterIssue(
                    id=_PythonLintCodes.PYT302,
                    message="Public Python 3 modules must be installed to '/usr/lib/python3/dist-packages'.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3.12/dist-packages",
                ),
                LinterIssue(
                    id=_PythonLintCodes.PYT303,
                    message="Architecture-independent private modules must be installed to '/usr/share/py-foo', not '/usr/lib/py-foo'.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/py-foo",
                ),
                LinterIssue(
                    id=_PythonLintCodes.PYT304,
                    message="Architecture-dependent files must be installed to '/usr/lib/py-foo', not '/usr/share/py-foo'.",
                    severity=Severity.WARNING,
                    filename="/usr/share/py-foo/foo.so",
                ),
                LinterIssue(
                    id=_PythonLintCodes.PYT305,
                    message="Python console script shebangs must be '#!/usr/bin/python3'.",
                    severity=Severity.WARNING,
                    filename="/usr/bin/my-tool",
                ),
                LinterIssue(
                    id=_PythonLintCodes.PYT306,
                    message="'__pycache__' directories must not be present.",
                    severity=Severity.WARNING,
                    filename="/usr/lib/python3/dist-packages/__pycache__",
                ),
            },
            id="kitchen-sink",
        ),
    ],
)
def test_post_run(mocker, case: str, expected: set[LinterIssue]) -> None:
    mocker.patch("bincraft.lint.python._is_python_project", return_value=True)
    art_dir = POST_DIR / "post_run" / case
    project = SourceProject.model_validate(
        {
            "name": "py-foo",
            "version": "0.1",
            "base": "ubuntu@24.04",
            "summary": "Test",
            "description": "Test",
            "platforms": {"amd64": None},
            "parts": {"part": {"plugin": "python", "source": "."}},
        }
    )
    ctx = LintContext(project_dir=art_dir, artifact_dirs=[art_dir], project=project)
    assert set(PythonPostLinter().run(ctx)) == expected


@pytest.mark.parametrize(
    ("case", "expected"),
    [
        pytest.param("happy", set(), id="happy"),
        pytest.param(
            "kitchen-sink",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT101,
                    message="Python package names must be prefixed with 'py-'.",
                    severity=Severity.WARNING,
                    filename=PROJECT_FILE,
                ),
            },
            id="kitchen-sink",
        ),
    ],
)
def test_pre_run(case: str, expected: set[LinterIssue]) -> None:
    project = load_project(PRE_DIR / "pre_run" / case)
    ctx = LintContext(
        project_dir=PRE_DIR / "pre_run" / case, artifact_dirs=[], project=project
    )
    assert set(PythonPreLinter().run(ctx)) == expected


@pytest.mark.parametrize(
    ("parts", "expected"),
    [
        pytest.param(
            {"py-foo": {"plugin": "python", "source": "."}},
            True,
            id="python-plugin",
        ),
        pytest.param(
            {"py-foo": {"plugin": "nil", "source": "."}},
            False,
            id="no-python-plugin",
        ),
        pytest.param(
            {
                "data": {"plugin": "nil", "source": "."},
                "wheel": {"plugin": "python", "source": "."},
            },
            True,
            id="any-part-sufficient",
        ),
    ],
)
def test_is_python_project_from_project_model(
    tmp_path: Path, parts: dict, expected: bool
) -> None:
    """Detect Python projects from the parsed project model."""
    project = SourceProject.model_validate(
        {
            "name": "py-foo",
            "version": "0.1",
            "base": "ubuntu@24.04",
            "summary": "Test",
            "description": "Test",
            "platforms": {"amd64": None},
            "parts": parts,
        }
    )
    ctx = LintContext(project_dir=tmp_path, artifact_dirs=[], project=project)
    assert _is_python_project(ctx) is expected


@pytest.mark.parametrize(
    "rel_path",
    [
        pytest.param("usr/lib/python3/dist-packages", id="dist-packages-dir"),
        pytest.param("usr/lib/python3.12/site-packages", id="site-packages-dir"),
    ],
)
def test_is_python_project_artifact_signals(tmp_path: Path, rel_path: str) -> None:
    """Detect Python artifacts by filesystem signals when no project model is present."""
    full_path = tmp_path / rel_path
    full_path.mkdir(parents=True, exist_ok=True)
    ctx = LintContext(project_dir=tmp_path, artifact_dirs=[tmp_path], project=None)
    assert _is_python_project(ctx) is True


def test_is_python_project_artifact_no_signals(tmp_path: Path) -> None:
    """Return False for an artifact with no Python signals."""
    (tmp_path / "usr" / "bin").mkdir(parents=True)
    (tmp_path / "usr" / "bin" / "my-tool").touch()
    ctx = LintContext(project_dir=tmp_path, artifact_dirs=[tmp_path], project=None)
    assert _is_python_project(ctx) is False


def test_is_python_project_no_artifact_dirs(tmp_path: Path) -> None:
    """Return False when there are no artifact dirs and no project model."""
    ctx = LintContext(project_dir=tmp_path, artifact_dirs=[], project=None)
    assert _is_python_project(ctx) is False


@pytest.mark.parametrize(
    "linter_cls",
    [
        pytest.param(PythonPreLinter, id="pre"),
        pytest.param(PythonPostLinter, id="post"),
    ],
)
def test_python_linters_skip_non_python_project(
    tmp_path: Path, linter_cls: type
) -> None:
    """Neither Python linter emits issues for a project with no Python parts."""
    project = SourceProject.model_validate(
        {
            "name": "not-python",
            "version": "0.1",
            "base": "ubuntu@24.04",
            "summary": "Test",
            "description": "Test",
            "platforms": {"amd64": None},
            "parts": {"part": {"plugin": "nil", "source": "."}},
        }
    )
    ctx = LintContext(project_dir=tmp_path, artifact_dirs=[tmp_path], project=project)
    assert list(linter_cls().run(ctx)) == []


@pytest.mark.parametrize(
    ("art_case", "expected"),
    [
        pytest.param("pure-python-happy", set(), id="pure-python-happy"),
        pytest.param("pure-python-build-tag", set(), id="pure-python-build-tag"),
        pytest.param(
            "pure-python-wrong-name",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT201,
                    message="Wheel filename does not match the expected name. Do not rename wheel files produced by the build.",
                    severity=Severity.WARNING,
                    filename="/usr/share/python-wheels/bar-1.0-py3-none-any.whl",
                )
            },
            id="pure-python-wrong-name",
        ),
        pytest.param(
            "pure-python-wrong-tags",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT201,
                    message="Wheel filename does not match the expected name. Do not rename wheel files produced by the build.",
                    severity=Severity.WARNING,
                    filename="/usr/share/python-wheels/foo-1.0-cp312-cp312-linux_x86_64.whl",
                )
            },
            id="pure-python-wrong-tags",
        ),
        pytest.param("compiled-amd64-happy", set(), id="compiled-amd64-happy"),
        pytest.param(
            "compiled-amd64-wrong-platform",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT201,
                    message="Wheel filename does not match the expected name. Do not rename wheel files produced by the build.",
                    severity=Severity.WARNING,
                    filename="/usr/share/python-wheels/foo-1.0-cp312-cp312-linux_aarch64.whl",
                )
            },
            id="compiled-amd64-wrong-platform",
        ),
        pytest.param(
            "compiled-amd64-pure-tags",
            {
                LinterIssue(
                    id=_PythonLintCodes.PYT201,
                    message="Wheel filename does not match the expected name. Do not rename wheel files produced by the build.",
                    severity=Severity.WARNING,
                    filename="/usr/share/python-wheels/foo-1.0-py3-none-any.whl",
                )
            },
            id="compiled-amd64-pure-tags",
        ),
    ],
)
def test_lint_wheel_filenames(
    art_case: str, expected: set[LinterIssue], mocker: MockerFixture
) -> None:
    # Wheel version segments are read from each wheel's METADATA; mock the
    # helper so empty placeholder files can stand in for real wheels.
    mocker.patch.object(PythonPostLinter, "_wheel_version", return_value="1.0")
    art_dir = POST_DIR / "wheel_filenames" / art_case
    issues = PythonPostLinter._lint_wheel_filenames(art_dir)
    assert set(issues) == expected


@pytest.mark.parametrize(
    ("case", "matches", "no_matches", "wheel_version"),
    [
        pytest.param(
            "pure-python",
            ["foo-1.0-py3-none-any.whl"],
            [
                "foo-1.0-cp312-cp312-linux_x86_64.whl",
                "foo-1.0-py3-none-any.tar.gz",
                "py_foo-1.0-py3-none-any.whl",
            ],
            "1.0",
            id="pure-python",
        ),
        pytest.param(
            "pure-python",
            ["foo-1.0-py3-none-any.whl", "foo-1.0-1-py3-none-any.whl"],
            [],
            "1.0",
            id="pure-python-build-tag-tolerated",
        ),
        # The version segment must match the wheel's METADATA version.
        pytest.param(
            "pure-python",
            ["foo-2.0-py3-none-any.whl"],
            ["foo-1.0-py3-none-any.whl"],
            "2.0",
            id="pure-python-version-mismatch",
        ),
        pytest.param(
            "compiled-amd64",
            ["foo-1.0-cp312-cp312-linux_x86_64.whl"],
            [
                "foo-1.0-py3-none-any.whl",
                "foo-1.0-cp312-cp312-linux_aarch64.whl",
            ],
            "1.0",
            id="compiled-amd64",
        ),
        pytest.param(
            "compiled-amd64",
            ["foo-1.0-1-cp312-cp312-linux_x86_64.whl"],
            [],
            "1.0",
            id="compiled-amd64-build-tag-tolerated",
        ),
        pytest.param(
            "compiled-any",
            ["foo-1.0-cp312-cp312-any.whl"],
            [
                "foo-1.0-cp312-cp312-linux_any.whl",
                "foo-1.0-cp312-cp312-linux_x86_64.whl",
            ],
            "1.0",
            id="compiled-any",
        ),
        # An unreadable wheel (no METADATA) leaves the version segment as a
        # wildcard.
        pytest.param(
            "pure-python",
            ["foo-1.0-py3-none-any.whl", "foo-2.0-py3-none-any.whl"],
            [],
            None,
            id="version-unreadable",
        ),
    ],
)
def test_expected_wheel_pattern(
    case: str,
    matches: list[str],
    no_matches: list[str],
    wheel_version: str | None,
    mocker: MockerFixture,
) -> None:
    # Wheel version segments are read from each wheel's METADATA; mock the
    # helper to avoid bundling real wheels as test inputs.
    mocker.patch.object(PythonPostLinter, "_wheel_version", return_value=wheel_version)
    art_dir = POST_DIR / "wheel_pattern" / case
    pattern = PythonPostLinter._expected_wheel_pattern(art_dir, art_dir / "mock.whl")

    for name in matches:
        assert pattern.match(name), f"{name!r} should match {pattern.pattern!r}"
    for name in no_matches:
        assert not pattern.match(name), f"{name!r} should not match {pattern.pattern!r}"


@pytest.mark.parametrize(
    ("files", "expected"),
    [
        pytest.param(
            {"foo-1.0.dist-info/METADATA": b"Metadata-Version: 2.4\nVersion: 1.0\n"},
            "1.0",
            id="happy",
        ),
        pytest.param(
            {
                "foo/module.py": b"",
                "foo-2.0.dist-info/METADATA": b"Metadata-Version: 2.4\nVersion: 2.0\n",
            },
            "2.0",
            id="nested-dist-info",
        ),
        pytest.param({"foo/module.py": b""}, None, id="no-metadata"),
        pytest.param(
            {"foo-1.0.dist-info/METADATA": b"Metadata-Version: 2.4\n"},
            None,
            id="no-version-field",
        ),
    ],
)
def test_wheel_version(
    tmp_path: Path, files: dict[str, bytes], expected: str | None
) -> None:
    """The version is read from the wheel's top-level dist-info METADATA."""
    wheel = tmp_path / "foo-1.0-py3-none-any.whl"
    with zipfile.ZipFile(wheel, "w") as zf:
        for arcname, content in files.items():
            zf.writestr(arcname, content)
    assert PythonPostLinter._wheel_version(wheel) == expected


@pytest.mark.parametrize(
    "content",
    [
        pytest.param(b"", id="empty-file"),
        pytest.param(b"not a zip archive", id="corrupt-wheel"),
    ],
)
def test_wheel_version_unreadable(tmp_path: Path, content: bytes) -> None:
    """Unreadable wheels return None rather than raising."""
    wheel = tmp_path / "foo-1.0-py3-none-any.whl"
    wheel.write_bytes(content)
    assert PythonPostLinter._wheel_version(wheel) is None
