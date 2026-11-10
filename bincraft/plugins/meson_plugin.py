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
"""The Bincraft meson plugin."""

from __future__ import annotations

import pathlib
import re
import shlex
import sys
from collections.abc import Mapping
from typing import Any, Literal, cast

from craft_parts import infos
from craft_parts.plugins import PluginProperties
from typing_extensions import override

from bincraft import models
from bincraft.plugins import meson_introspect
from bincraft.plugins.base_plugin import BincraftPlugin

_BUILD_SUBDIR = "_meson"
_BUILD_DIR = f'"${{CRAFT_PART_BUILD}}/{_BUILD_SUBDIR}"'

_SLICE_NAMES = ("bins", "libs", "dev", "data", "doc", "config", "tests")

# The slice for the files that meson tags at install time, whatever their location.
_TAG_SLICES = {
    "devel": "dev",
    "doc": "doc",
    "man": "doc",
    "i18n": "data",
    "tests": "tests",
}

_DOC_DIRS = {"doc", "man", "help", "devhelp", "info", "gtk-doc"}
_DEV_SHARE_DIRS = {"gir-1.0", "vala", "aclocal"}
_TRIPLET_RE = re.compile(r"^[a-z0-9_]+-linux-[a-z0-9]+$")


def _classify(file: pathlib.PurePosixPath) -> tuple[str, str]:
    """Return the slice that a file belongs in, and the path to list for it.

    Directories that hold many files are listed once, with a glob.
    """
    parts = file.parts
    path = f"/{file}"

    match parts:
        case ("etc", *_):
            return "config", "/etc/**"
        case ("usr", "bin" | "sbin" | "libexec", *_) | ("bin" | "sbin", _, *_):
            return "bins", path
        case ("usr", "include", *_):
            return "dev", "/usr/include/**"
        case ("usr", "lib", _, *_):
            return _classify_lib(parts)
        case ("usr", "share", _, *_):
            return _classify_share(parts)
    return "data", path


def _classify_lib(parts: tuple[str, ...]) -> tuple[str, str]:
    match parts:
        case ("usr", "lib", triplet, _, *_) if _TRIPLET_RE.match(triplet):
            root = parts[:3]
        case _:
            root = parts[:2]
    relative = parts[len(root) :]
    path = "/" + "/".join(parts)

    if relative[0] == "pkgconfig":
        return "dev", path
    if relative[0] == "cmake":
        return "dev", f"/{'/'.join(root)}/cmake/**"
    if len(relative) == 1:
        name = relative[0]
        if name.endswith((".a", ".la", ".so")):
            return "dev", path
    return "libs", path


def _classify_share(parts: tuple[str, ...]) -> tuple[str, str]:
    path = "/" + "/".join(parts)
    match parts:
        case ("usr", "share", _):
            return "data", path
    directory = parts[2]
    if directory == "pkgconfig":
        return "dev", path
    glob = f"/usr/share/{directory}/**"
    if directory in _DOC_DIRS:
        return "doc", glob
    if directory in _DEV_SHARE_DIRS:
        return "dev", glob
    return "data", glob


def _slice_for_tag(
    tag: str | None, slice_name: str, file: pathlib.PurePosixPath
) -> str:
    """Return the slice of a file, given its install tag and the one from its path."""
    if tag == "runtime":
        is_library = file.name.endswith(".so") or ".so." in file.name
        return "libs" if slice_name == "dev" and is_library else slice_name
    return _TAG_SLICES.get(tag or "", slice_name)


def _tag_of(file: pathlib.PurePosixPath, tags: Mapping[str, str | None]) -> str | None:
    """Return the value for a file, or for the directory it was installed in."""
    for candidate in (file, *file.parents):
        if (path := f"/{candidate}") in tags:
            return tags[path]
    return None


class MesonPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the meson plugin."""

    plugin: Literal["meson"] = "meson"

    meson_parameters: list[str] = []
    meson_resolve_dependencies: bool = True
    meson_vendored_subprojects: list[str] = []

    source: str


class MesonPlugin(BincraftPlugin):
    """Build a project that uses the Meson build system."""

    properties_class = MesonPluginProperties

    def __init__(
        self, *, properties: PluginProperties, part_info: infos.PartInfo
    ) -> None:
        super().__init__(properties=properties, part_info=part_info)
        self.default_setup_parameters = [
            "--backend=ninja",
            "--wrap-mode=nofallback",
            "--prefix=/usr",
            "--bindir=bin",
            "--sbindir=sbin",
            f"--libdir=lib/{part_info.arch_triplet_build_for}",
            "--libexecdir=libexec",
            "--includedir=include",
            "--datadir=share",
            "--sysconfdir=/etc",
            "--localstatedir=/var",
        ]

    @override
    def get_build_snaps(self) -> set[str]:
        """Return build-time snap dependencies for this plugin."""
        return set()

    @override
    def get_build_packages(self) -> set[str]:
        """Return build-time apt package dependencies for this plugin."""
        options = cast(MesonPluginProperties, self._options)
        packages = {"meson", "ninja-build", "pkgconf"}
        if options.meson_resolve_dependencies:
            packages.add("apt-file")
        return packages

    @override
    def get_build_environment(self) -> dict[str, str]:
        """Return environment variables required during part build."""
        return {}

    @override
    def get_build_commands(self) -> list[str]:
        """Return shell commands that configure, build and install the part."""
        options = cast(MesonPluginProperties, self._options)
        setup = [
            "meson",
            "setup",
            _BUILD_DIR,
            '"${CRAFT_PART_SRC_WORK}"',
            *self.default_setup_parameters,
            *(shlex.quote(parameter) for parameter in options.meson_parameters),
        ]
        return [
            *self._dependency_commands(),
            " ".join(setup),
            f"meson compile -C {_BUILD_DIR}",
            f'meson install -C {_BUILD_DIR} --destdir "${{CRAFT_PART_INSTALL}}"',
        ]

    def _dependency_commands(self) -> list[str]:
        """Return the commands that install what the sources ask for."""
        options = cast(MesonPluginProperties, self._options)
        if not options.meson_resolve_dependencies:
            return []

        triplet = self._part_info.arch_triplet_build_for
        vendor = "".join(
            f" --vendor {shlex.quote(name)}"
            for name in options.meson_vendored_subprojects
        )
        resolve = (
            f'packages=$("{sys.executable}" -m bincraft.plugins.meson_deps '
            f'"${{CRAFT_PART_SRC_WORK}}" --arch-triplet {triplet}{vendor})'
        )
        return [
            resolve,
            (
                '[ -z "${packages}" ] || '
                "apt-get install --yes --no-install-recommends ${packages}"
            ),
        ]

    @override
    @classmethod
    def get_slices(
        cls, primed_files: set[pathlib.Path], part_name: str, *, is_multi_part: bool
    ) -> dict[str, models.Slice]:
        """Generate slice definitions for a Meson part.

        The files are sorted into slices by where Meson installs them:

        bins:   executables in the bin, sbin and libexec directories
        libs:   shared libraries, GObject typelibs and loadable modules
        dev:    headers, unversioned library links, static libraries,
                pkg-config and CMake files, GIR and Vala bindings
        data:   the rest of the architecture-independent data and files
        doc:    manual pages, documentation and help
        config: the files in /etc

        The slices that would be empty are left out.
        """
        return cls._get_slices(primed_files, part_name, is_multi_part, {})

    @override
    @classmethod
    def get_slices_from_build(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        *,
        is_multi_part: bool,
        build_dir: pathlib.Path,
    ) -> dict[str, models.Slice]:
        """Generate slice definitions for a Meson part, using its install tags.

        Meson tags what it installs, such as "runtime" for the executables and
        libraries, "devel" for the headers, "doc", "man", "i18n" and "tests".
        The tags are more reliable than the location, so they take precedence:
        a file tagged "devel" goes into the dev slice wherever it is, and one
        tagged "tests" goes into the tests slice. Files that meson does not tag,
        and the tags that have no slice, are sorted by location.
        """
        tags = cls._read_install_tags(build_dir)
        vendored = cls._read_install_subprojects(build_dir)
        return cls._get_slices(primed_files, part_name, is_multi_part, tags, vendored)

    @staticmethod
    def _read_install_subprojects(build_dir: pathlib.Path) -> dict[str, str]:
        """Read which installed files or directories a subproject installed.

        :returns: The subproject that installed each destination, for those
            that a subproject installed.
        """
        info = meson_introspect.read_build_info(
            build_dir / _BUILD_SUBDIR, "installed", "install_plan"
        )
        installed = info.get("installed", {})
        try:
            return {
                installed[source]: item["subproject"]
                for entries in info.get("install_plan", {}).values()
                for source, item in entries.items()
                if source in installed and item.get("subproject")
            }
        except (AttributeError, TypeError, KeyError):
            return {}

    @staticmethod
    def _read_install_tags(build_dir: pathlib.Path) -> dict[str, str | None]:
        """Read the install tag of each installed file or directory.

        The install plan has the tags, and the list of installed files tells
        where each source ends up. Both are in the build directory.

        :returns: The tag of each destination, or an empty mapping if the build
            directory has no usable data.
        """
        info = meson_introspect.read_build_info(
            build_dir / _BUILD_SUBDIR, "installed", "install_plan"
        )
        installed = info.get("installed", {})
        try:
            return {
                installed[source]: item.get("tag")
                for entries in info.get("install_plan", {}).values()
                for source, item in entries.items()
                if source in installed
            }
        except (AttributeError, TypeError):
            return {}

    @classmethod
    def _get_slices(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        is_multi_part: bool,  # noqa: FBT001
        tags: dict[str, str | None],
        vendored: dict[str, str] | None = None,
    ) -> dict[str, models.Slice]:
        entries = []
        for file in sorted(primed_files):
            pure = pathlib.PurePosixPath(file)
            base_slice, base_path = _classify(pure)
            if subproject := _tag_of(pure, vendored or {}):
                # What a vendored subproject installs is kept apart.
                slice_name = f"vendor-{subproject}"
            else:
                slice_name = _slice_for_tag(_tag_of(pure, tags), base_slice, pure)
            entries.append((pure, base_slice, base_path, slice_name))

        # A glob must not cover files that belong in another slice.
        split = {
            base_path
            for _, base_slice, base_path, slice_name in entries
            if base_path.endswith("/**") and slice_name != base_slice
        }
        contents: dict[str, dict[str, Any]] = {name: {} for name in _SLICE_NAMES}
        for pure, base_slice, base_path, slice_name in entries:
            exact = slice_name != base_slice or base_path in split
            contents.setdefault(slice_name, {})[f"/{pure}" if exact else base_path] = (
                None
            )

        return {
            (f"{name}-{part_name}" if is_multi_part else name): models.Slice(
                contents=dict(sorted(paths.items()))
            )
            for name, paths in contents.items()
            if paths
        }
