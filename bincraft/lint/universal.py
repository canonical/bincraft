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

from __future__ import annotations

import enum
from collections.abc import Iterable
from pathlib import Path

import craft_cli.utils
from craft_application.lint import (
    AbstractLinter,
    LintContext,
    LinterIssue,
    Severity,
    Stage,
)
from craft_cli import emit
from typing_extensions import override

from bincraft.utils import StrEnum

_SYMLINK_BASE_DIRS = {"bin", "lib", "lib*", "sbin"}
_PERMITTED_BIN_DIRS = {"usr/bin", "usr/sbin", "usr/libexec"}


class _UniversalLintCodes(StrEnum):
    ##########
    # UNI1-- #
    ##########
    # Universal policies for all base files with no particular pattern or relationship.
    UNI101 = enum.auto()
    """The globs "/bin", "/lib", "/lib*", and "/sbin" must not be installed to by packages"""

    UNI102 = enum.auto()
    """Symlinks matching the globs "/bin", "/lib", "/lib*", and "/sbin" must point to their /usr equivalent."""

    ##########
    # UNI2-- #
    ##########
    # Universal policies for bin directories.
    UNI201 = enum.auto()
    """Executable files may only exist under "/usr/bin", "/usr/sbin", or "/usr/libexec"."""

    UNI202 = enum.auto()
    """Executable files may not be duplicated between "/usr/bin/", "/usr/sbin", or "/usr/libexec"."""

    UNI203 = enum.auto()
    """Files under "/usr/bin", "/usr/sbin", or "/usr/libexec" must be executable."""

    UNI204 = enum.auto()
    """"/usr/bin" and "/usr/sbin" must not contain subdirectories."""

    UNI205 = enum.auto()
    """Among the bin dirs, only "/usr/bin" and "/usr/sbin" may contain symlinks."""


class UniversalPolicyLinter(AbstractLinter):
    """The universal linter enforces the universal hierarchy policies."""

    name = "universal"
    stage = Stage.POST

    @override
    def run(self, ctx: LintContext) -> Iterable[LinterIssue]:
        """Run the linter."""
        emit.debug(f"Running {self.name} linter")
        for artifact_dir in ctx.artifact_dirs:
            yield from self._lint_base_dir_symlinks(artifact_dir)
            yield from self._lint_base_dir_improper_symlinks(artifact_dir)
            yield from self._lint_bin_dir_has_all_executables(artifact_dir)
            yield from self._lint_bin_dir_duplicates(artifact_dir)
            yield from self._lint_bin_dir_only_executables(artifact_dir)
            yield from self._lint_bin_dir_no_subdirs(artifact_dir)
            yield from self._lint_bin_dir_no_symlinks_allowed(artifact_dir)

    @classmethod
    def _lint_base_dir_symlinks(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        """Artifacts that create these directories should be rejected."""
        emit.trace("Linting base directory symlinks")
        for base_dir_pat in _SYMLINK_BASE_DIRS:
            for file in artifact_dir.glob(base_dir_pat):
                if file.is_symlink():
                    continue
                bad_file = cls._build_bad_file(file, artifact_dir)
                error_msg = (
                    f"Packages must not create files matching '/{base_dir_pat}'. "
                    f"Install packages to '/usr/{base_dir_pat}' instead, or delete '{bad_file}'."
                )
                yield LinterIssue(
                    id=_UniversalLintCodes.UNI101,
                    message=error_msg,
                    severity=Severity.WARNING,
                    filename=str(bad_file),
                )

    @classmethod
    def _lint_base_dir_improper_symlinks(
        cls, artifact_dir: Path
    ) -> Iterable[LinterIssue]:
        """Artifacts that create base dir symlinks must point to their /usr equivalent."""
        emit.trace("Linting base directory symlink targets")
        for base_dir_pat in _SYMLINK_BASE_DIRS:
            for file in artifact_dir.glob(base_dir_pat):
                if not file.is_symlink():
                    continue
                expected = Path("usr") / file.name
                target = file.readlink()
                # Accept both relative ("usr/bin") and absolute ("/usr/bin") symlink targets.
                if target not in (expected, Path("/") / expected):
                    bad_file = cls._build_bad_file(file, artifact_dir)
                    yield LinterIssue(
                        id=_UniversalLintCodes.UNI102,
                        message=f"'/{file.name}' must either be absent or a symlink to '/usr/{file.name}'.",
                        severity=Severity.WARNING,
                        filename=bad_file,
                    )

    @classmethod
    def _lint_bin_dir_has_all_executables(
        cls, artifact_dir: Path
    ) -> Iterable[LinterIssue]:
        """Artifacts that put executables outside of the allowed paths should be rejected."""
        emit.trace(
            "Linting presence of executables outside of designated base directories"
        )
        # Sorted for consistent messaging & tests
        allowed_locs = craft_cli.utils.humanize_list(
            [f"'{Path('/') / bin_dir}'" for bin_dir in sorted(_PERMITTED_BIN_DIRS)],
            conjunction="or",
        )
        error_msg = (
            f"Packages must not create executable files outside of {allowed_locs}."
        )

        for file in artifact_dir.rglob("*"):
            if (
                file.is_file()
                and (file.lstat().st_mode & 0o111)
                and not any(
                    file.is_relative_to(artifact_dir / bin_dir)
                    for bin_dir in _PERMITTED_BIN_DIRS
                )
            ):
                bad_file = cls._build_bad_file(file, artifact_dir)
                yield LinterIssue(
                    id=_UniversalLintCodes.UNI201,
                    message=error_msg,
                    severity=Severity.WARNING,
                    filename=bad_file,
                )

    @classmethod
    def _lint_bin_dir_duplicates(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        """Artifacts cannot install an executable with the same name into multiple bin directories."""
        emit.trace("Linting uniqueness of executable names")
        # Mapping of each executable to the dirs that contain it
        executables_in_dir: dict[str, set[Path]] = {}
        for bin_dir in _PERMITTED_BIN_DIRS:
            for file in (artifact_dir / bin_dir).rglob("*"):
                # No need to check other properties, other linters ensure things like
                # the exec bit
                if not file.is_dir():
                    executables_in_dir.setdefault(file.name, set()).add(file.parent)

        for executable, dirs in executables_in_dir.items():
            if len(dirs) == 1:
                continue

            blamed_dir, *other_dirs = sorted(dirs)
            others_str = craft_cli.utils.humanize_list(
                [f"{cls._build_bad_file(d, artifact_dir)!r}" for d in other_dirs]
            )
            bad_file = cls._build_bad_file(blamed_dir / executable, artifact_dir)
            yield LinterIssue(
                id=_UniversalLintCodes.UNI202,
                message=f"Duplicate executable {executable!r} also found in: {others_str}.",
                severity=Severity.WARNING,
                filename=bad_file,
            )

    @classmethod
    def _lint_bin_dir_only_executables(
        cls, artifact_dir: Path
    ) -> Iterable[LinterIssue]:
        """No non-executables permitted inside of the bin dirs."""
        emit.trace(
            "Linting presence of executables outside of designated base directories"
        )
        for bin_dir in _PERMITTED_BIN_DIRS:
            for file in (artifact_dir / bin_dir).rglob("*"):
                if file.is_file() and not (file.lstat().st_mode & 0o111):
                    bad_file = cls._build_bad_file(file, artifact_dir)
                    yield LinterIssue(
                        id=_UniversalLintCodes.UNI203,
                        message=f"Files under '/{bin_dir}' must be executables.",
                        severity=Severity.WARNING,
                        filename=bad_file,
                    )

    @classmethod
    def _lint_bin_dir_no_subdirs(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        """No subdirectories in bin dirs, other than "/usr/libexec"."""
        emit.trace("Linting presence of subdirectories in designated base directories")
        for bin_dir in _PERMITTED_BIN_DIRS:
            if bin_dir == "usr/libexec":
                continue

            for file in (artifact_dir / bin_dir).rglob("*"):
                if file.is_dir():
                    bad_file = cls._build_bad_file(file, artifact_dir)
                    yield LinterIssue(
                        id=_UniversalLintCodes.UNI204,
                        message=f"Subdirectories within '/{bin_dir}' are forbidden.",
                        severity=Severity.WARNING,
                        filename=bad_file,
                    )

    @classmethod
    def _lint_bin_dir_no_symlinks_allowed(
        cls, artifact_dir: Path
    ) -> Iterable[LinterIssue]:
        """Symlinks are only allowed within "/usr/bin" and "/usr/sbin"."""
        emit.trace("Linting presence of symlinks in designated base directories")
        for bin_dir in _PERMITTED_BIN_DIRS:
            if bin_dir in ("usr/bin", "usr/sbin"):
                continue

            for file in (artifact_dir / bin_dir).rglob("*"):
                if file.is_symlink():
                    bad_file = cls._build_bad_file(file, artifact_dir)
                    yield LinterIssue(
                        id=_UniversalLintCodes.UNI205,
                        message=f"Symlinks within '/{bin_dir}' are forbidden.",
                        severity=Severity.WARNING,
                        filename=bad_file,
                    )

    @staticmethod
    def _build_bad_file(offending_file: Path, artifact_dir: Path) -> str:
        """Create a string for printing clearer error messages about bad files found by the linter.

        For example, passing the file "/path/to/artifact/dir/usr/bin/foo" and the artifact directory
        "/path/to/artifact/dir" returns the string "/usr/bin/foo".

        :param offending_file: Absolute path to the offending file on-disk.
        :param artifact_dir: Absolute path to the artifact directory on-disk.

        :returns: A string path to the offending file, relative to the `artifact_dir`, prefixed with a `/`.
        """
        bad_file = Path("/") / offending_file.relative_to(artifact_dir)
        return str(bad_file)
