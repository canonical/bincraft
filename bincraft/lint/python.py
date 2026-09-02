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

"""The Python linter."""

import email
import enum
import itertools
import re
import zipfile
from collections.abc import Iterable
from pathlib import Path
from typing import cast

from craft_application.lint import (
    AbstractLinter,
    LintContext,
    LinterIssue,
    Severity,
    Stage,
)
from craft_cli import emit
from craft_platforms import DebianArchitecture
from typing_extensions import override

from bincraft.models import SourceMetadata, SourceProject
from bincraft.utils import StrEnum


class _PythonLintCodes(StrEnum):
    ##########
    # PYT1-- #
    ##########
    # Package identity and version-targeting policies.
    PYT101 = enum.auto()
    """Package names must begin with 'py-'."""

    ##########
    # PYT2-- #
    ##########
    # Build configuration policies.
    PYT201 = enum.auto()
    """Wheel filenames must match the expected pattern derived from the project manifest."""

    ##########
    # PYT3-- #
    ##########
    # Artifact content and installation path policies.
    PYT301 = enum.auto()
    """Output artifact files must be in wheel or sdist format; egg files are not permitted."""

    PYT302 = enum.auto()
    """Public Python 3 modules must be installed exclusively to '/usr/lib/python3/dist-packages'."""

    PYT303 = enum.auto()
    """Architecture-dependent private Python 3 modules must be installed only to '/usr/lib/$PACKAGE'."""

    PYT304 = enum.auto()
    """Architecture-independent private Python 3 modules must be installed only to '/usr/share/$PACKAGE'."""

    PYT305 = enum.auto()
    """Console script shebangs must be '#!/usr/bin/python3'."""

    PYT306 = enum.auto()
    """Compiled bytecode (.pyc) files and '__pycache__' directories must not be present."""


# The project manifest filename; kept as a literal to avoid a circular import
# through bincraft.application.
PROJECT_FILE = "bincraft.yaml"


def _is_shared_object(path: Path) -> bool:
    """Check if the path points to a shared object file (.so)."""
    return path.is_file() and not path.is_symlink() and ".so" in path.suffixes


def _is_python_project(ctx: LintContext) -> bool:
    """Determine if this appears to be a Python project."""
    # Check if any part uses the Python plugin
    if ctx.project is not None and any(
        part.get("plugin") == "python" for part in ctx.project.parts.values()
    ):
        return True

    # Check for any python outputs in the artifact
    python_globs = ("**/dist-packages", "**/site-packages")
    return any(
        any(artifact_dir.glob(glob))
        for artifact_dir in ctx.artifact_dirs
        for glob in python_globs
    )


class PythonPreLinter(AbstractLinter):
    """The Python pre-linter enforces project attributes for the filesystem hierarchy policy."""

    name = "python-pre"
    stage = Stage.PRE

    @override
    def run(self, ctx: LintContext) -> Iterable[LinterIssue]:
        """Run the linter."""
        if not _is_python_project(ctx) or ctx.project is None:
            emit.debug(f"Skipping {self.name!r} linter")
            return

        emit.debug(f"Running {self.name!r} linter")

        yield from self._lint_name_has_py_prefix(cast("SourceProject", ctx.project))

    @classmethod
    def _lint_name_has_py_prefix(cls, project: SourceProject) -> Iterable[LinterIssue]:
        emit.trace("Linting for missing 'py-' prefix")
        if not project.name.startswith("py-"):
            yield LinterIssue(
                id=_PythonLintCodes.PYT101,
                message="Python package names must be prefixed with 'py-'.",
                severity=Severity.WARNING,
                filename=PROJECT_FILE,
            )


class PythonPostLinter(AbstractLinter):
    """The Python post-linter enforces filesystem hierarchy policies on built artifacts."""

    name = "python-post"
    stage = Stage.POST

    @override
    def run(self, ctx: LintContext) -> Iterable[LinterIssue]:
        """Run the linter."""
        if not _is_python_project(ctx):
            emit.debug(f"Skipping {self.name!r} linter")
            return

        emit.debug(f"Running {self.name!r} linter")
        for artifact_dir in ctx.artifact_dirs:
            yield from self._lint_no_egg_files(artifact_dir)
            yield from self._lint_no_bytecode(artifact_dir)
            yield from self._lint_console_script_shebangs(artifact_dir)
            yield from self._lint_public_module_paths(artifact_dir)
            yield from self._lint_wheel_filenames(artifact_dir)

            if ctx.project:
                project = cast("SourceProject", ctx.project)
                yield from self._lint_private_arch_dependent_module_paths(
                    artifact_dir, project
                )
                yield from self._lint_private_arch_independent_module_paths(
                    artifact_dir, project
                )

    @classmethod
    def _lint_wheel_filenames(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        """Reject wheel files whose filename does not match the expected pattern.

        Wheels produced by the Python plugin are placed under
        ``/usr/share/python-wheels/``.  The expected filename pattern is derived
        from the project manifest (name, version, platforms) and the artifact
        tree (presence of compiled extension modules).  The python and abi tag
        segments are left unchecked as they can't be easily, deterministically
        checked.
        """
        emit.trace("Linting wheel filenames")
        wheels_dir = artifact_dir / "usr" / "share" / "python-wheels"
        if not wheels_dir.is_dir():
            return
        for whl in wheels_dir.glob("*.whl"):
            if not whl.is_file():
                continue
            pattern = cls._expected_wheel_pattern(artifact_dir, whl)
            if not pattern.match(whl.name):
                yield LinterIssue(
                    id=_PythonLintCodes.PYT201,
                    message="Wheel filename does not match the expected name. Do not rename wheel files produced by the build.",
                    severity=Severity.WARNING,
                    filename=cls._build_bad_file(whl, artifact_dir),
                )

    @classmethod
    def _lint_no_egg_files(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        """Reject egg-format files from the artifact tree.

        Egg format (``*.egg``, ``*.egg-link``) is a legacy packaging format
        superseded by wheels.  Only wheel (``.whl``) and sdist archives are
        permitted as binary outputs.
        """
        emit.trace("Linting for egg-format files")
        for pattern in ("**/*.egg", "**/*.egg-link"):
            for egg_file in artifact_dir.glob(pattern):
                bad_file = cls._build_bad_file(egg_file, artifact_dir)
                yield LinterIssue(
                    id=_PythonLintCodes.PYT301,
                    message="Egg format files are not permitted, use sdists or wheels instead.",
                    severity=Severity.WARNING,
                    filename=bad_file,
                )

    @classmethod
    def _lint_public_module_paths(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        """Reject public Python modules installed outside of '/usr/lib/python3/dist-packages'.

        Any ``dist-packages`` or ``site-packages`` directory other than
        ``/usr/lib/python3/dist-packages`` is a non-standard location for public
        Python 3 modules.
        """
        emit.trace("Linting public Python module installation paths")
        correct_dir = artifact_dir / "usr" / "lib" / "python3" / "dist-packages"
        candidate_dirs = itertools.chain(
            artifact_dir.rglob("dist-packages"),
            artifact_dir.rglob("site-packages"),
        )
        for packages_dir in candidate_dirs:
            if packages_dir == correct_dir or not packages_dir.is_dir():
                continue
            bad_dir = cls._build_bad_file(packages_dir, artifact_dir)
            yield LinterIssue(
                id=_PythonLintCodes.PYT302,
                message=(
                    "Public Python 3 modules must be installed to "
                    "'/usr/lib/python3/dist-packages'."
                ),
                severity=Severity.WARNING,
                filename=bad_dir,
            )

    @classmethod
    def _lint_private_arch_dependent_module_paths(
        cls, artifact_dir: Path, project: SourceProject
    ) -> Iterable[LinterIssue]:
        """Reject architecture-dependent private modules placed outside '/usr/lib/$PACKAGE'.

        A directory under '/usr/lib/$PACKAGE' that contains no compiled extension
        modules ('*.so*') is architecture-independent and must instead be placed
        under '/usr/share/$PACKAGE'.
        """
        emit.trace("Linting private arch-dependent Python module paths")
        lib_pkg_dir = artifact_dir / "usr" / "lib" / project.name
        if not lib_pkg_dir.is_dir():
            return
        # If the package directory contains no .so files at all, the entire
        # directory is architecture-independent and belongs under /usr/share/$PACKAGE.
        has_shared_objects = any(_is_shared_object(f) for f in lib_pkg_dir.rglob("*"))
        if not has_shared_objects:
            bad_dir = cls._build_bad_file(lib_pkg_dir, artifact_dir)
            yield LinterIssue(
                id=_PythonLintCodes.PYT303,
                message=(
                    f"Architecture-independent private modules must be installed "
                    f"to '/usr/share/{project.name}', not '/usr/lib/{project.name}'."
                ),
                severity=Severity.WARNING,
                filename=bad_dir,
            )

    @classmethod
    def _lint_private_arch_independent_module_paths(
        cls, artifact_dir: Path, project: SourceProject
    ) -> Iterable[LinterIssue]:
        """Reject architecture-dependent files placed under '/usr/share/$PACKAGE'.

        Compiled extension modules ('*.so') are architecture-dependent and must
        live under '/usr/lib/$PACKAGE', not '/usr/share/$PACKAGE'.
        """
        emit.trace("Linting private arch-independent Python module paths")
        share_pkg_dir = artifact_dir / "usr" / "share" / project.name
        if not share_pkg_dir.is_dir():
            return
        for so_file in share_pkg_dir.rglob("*"):
            if not _is_shared_object(so_file):
                continue
            bad_file = cls._build_bad_file(so_file, artifact_dir)
            yield LinterIssue(
                id=_PythonLintCodes.PYT304,
                message=(
                    f"Architecture-dependent files must be installed to "
                    f"'/usr/lib/{project.name}', not '/usr/share/{project.name}'."
                ),
                severity=Severity.WARNING,
                filename=bad_file,
            )

    @classmethod
    def _lint_console_script_shebangs(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        """Require '#!/usr/bin/python3' as the shebang for all Python console scripts.

        UNI201 guarantees executables only exist under '/usr/bin', '/usr/sbin',
        and '/usr/libexec', so the shebang scan is limited to those directories.
        """
        emit.trace("Linting Python console script shebangs")
        bin_dirs = ("usr/bin", "usr/sbin", "usr/libexec")
        for bin_dir in bin_dirs:
            for script in (artifact_dir / bin_dir).rglob("*"):
                if not script.is_file() or script.is_symlink():
                    continue

                # Chunked (OS page size) binary read to avoid choking on actual binary executables or
                # large files
                with script.open("rb") as f:
                    # No shebang in the first place
                    if f.read(2) != b"#!":
                        continue
                    interpreter = f.readline().rstrip()

                # Make sure that it's specifically meant to be run by Python and not, say, Node or Bash.
                if b"python" not in interpreter:
                    continue

                # It's a Python script; the interpreter must be /usr/bin/python3.
                if interpreter != b"/usr/bin/python3":
                    yield LinterIssue(
                        id=_PythonLintCodes.PYT305,
                        message=(
                            "Python console script shebangs must be '#!/usr/bin/python3'."
                        ),
                        severity=Severity.WARNING,
                        filename=cls._build_bad_file(script, artifact_dir),
                    )

    @classmethod
    def _lint_no_bytecode(cls, artifact_dir: Path) -> Iterable[LinterIssue]:
        """Reject compiled bytecode and cache directories from the artifact tree.

        Debian policy does not package ``.pyc`` files or ``__pycache__``
        directories; these are generated at install-time by a maintainer script.
        """
        emit.trace("Linting for compiled bytecode")
        # Report __pycache__ directories as a whole rather than listing each
        # .pyc file inside them individually.
        for cache_dir in artifact_dir.rglob("__pycache__"):
            if not cache_dir.is_dir():
                continue
            yield LinterIssue(
                id=_PythonLintCodes.PYT306,
                message="'__pycache__' directories must not be present.",
                severity=Severity.WARNING,
                filename=cls._build_bad_file(cache_dir, artifact_dir),
            )
        # Also catch stray .pyc files that live outside of __pycache__.
        for pyc_file in artifact_dir.rglob("*.pyc"):
            if "__pycache__" in pyc_file.parts:
                continue
            yield LinterIssue(
                id=_PythonLintCodes.PYT306,
                message="Compiled bytecode files must not be present.",
                severity=Severity.WARNING,
                filename=cls._build_bad_file(pyc_file, artifact_dir),
            )

    @staticmethod
    def _wheel_version(whl: Path) -> str | None:
        """Read the upstream version from a wheel's METADATA file.

        :param whl: Path to the wheel file on-disk.

        :returns: The wheel's ``Version`` metadata, or ``None`` if the wheel
            is unreadable or the version cannot be found.
        """
        try:
            with zipfile.ZipFile(whl) as zf:
                for name in zf.namelist():
                    if name.count("/") == 1 and name.endswith(".dist-info/METADATA"):
                        message = email.message_from_bytes(zf.read(name))
                        return message.get("Version")
        except (OSError, zipfile.BadZipFile):
            pass
        return None

    @classmethod
    def _expected_wheel_pattern(cls, artifact_dir: Path, whl: Path) -> re.Pattern[str]:
        """Return a pattern matching the valid wheel filename for this project.

        Validates the distribution name, version, and platform tag segments.

        The distribution name is derived from the bincraft package name with
        its mandatory 'py-' prefix (PYT101) stripped, since the wheel is named
        after the upstream Python project, not the bincraft package.

        The version is read from the wheel's own METADATA file, and must be
        reflected verbatim in the filename.

        The python and abi tags cannot be reliably derived from the project,
        and so are left as wildcards.

        An optional build tag, if present, is tolerated.

        :param artifact_dir: Root of the artifact tree.
        :param whl: Path to the wheel file on-disk.

        :returns: A regex pattern that the wheel filename must match.
        """
        metadata_file = artifact_dir / "metadata.yaml"
        metadata = SourceMetadata.from_yaml_file(metadata_file)

        upstream_name = metadata.name.removeprefix("py-")

        # Per the wheel spec: runs of [-_.] -> "_", then lowercase.
        distribution = re.escape(re.sub(r"[-_.]+", "_", upstream_name).lower())
        # The version must match the wheel's METADATA; if the wheel cannot be
        # read, fall back to a wildcard to avoid spurious issues.
        version = (
            r"[^-]+"
            if (wheel_version := cls._wheel_version(whl)) is None
            else re.escape(wheel_version)
        )
        # Build tag is optional; must start with a digit if present.
        build_tag = r"(?:-\d\w*)?"

        has_so = any(_is_shared_object(f) for f in artifact_dir.rglob("*"))

        if not has_so:
            return re.compile(
                rf"^{distribution}-{version}{build_tag}-py3-none-any\.whl$"
            )

        target_arch = (
            "any"
            if metadata.architecture == "any"
            else "linux_" + DebianArchitecture(metadata.architecture).to_platform_arch()
        )
        return re.compile(
            rf"^{distribution}-{version}{build_tag}-[^-]+-[^-]+-{target_arch}\.whl$"
        )

    @staticmethod
    def _build_bad_file(offending_file: Path, artifact_dir: Path) -> str:
        """Create a string for printing clearer error messages about bad files.

        :param offending_file: Absolute path to the offending file on-disk.
        :param artifact_dir: Absolute path to the artifact directory on-disk.

        :returns: A string path relative to ``artifact_dir``, prefixed with ``/``.
        """
        return str(Path("/") / offending_file.relative_to(artifact_dir))
