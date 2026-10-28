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
from typing import Any, Literal, cast

from craft_parts import infos
from craft_parts.plugins import PluginProperties
from typing_extensions import override

from bincraft import models
from bincraft.plugins.base_plugin import BincraftPlugin

_SLICE_NAMES = ("bins", "libs", "dev", "data", "doc", "config")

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


class MesonPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the meson plugin."""

    plugin: Literal["meson"] = "meson"

    meson_parameters: list[str] = []
    meson_resolve_dependencies: bool = True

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
            '"${CRAFT_PART_BUILD}/_meson"',
            '"${CRAFT_PART_SRC_WORK}"',
            *self.default_setup_parameters,
            *(shlex.quote(parameter) for parameter in options.meson_parameters),
        ]
        return [
            *self._dependency_commands(),
            " ".join(setup),
            'meson compile -C "${CRAFT_PART_BUILD}/_meson"',
            'meson install -C "${CRAFT_PART_BUILD}/_meson" --destdir "${CRAFT_PART_INSTALL}"',
        ]

    def _dependency_commands(self) -> list[str]:
        """Return the commands that install what the sources ask for."""
        options = cast(MesonPluginProperties, self._options)
        if not options.meson_resolve_dependencies:
            return []

        triplet = self._part_info.arch_triplet_build_for
        resolve = (
            f'packages=$("{sys.executable}" -m bincraft.plugins.meson_deps '
            f'"${{CRAFT_PART_SRC_WORK}}" --arch-triplet {triplet})'
        )
        return [
            "apt-file update",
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
        contents: dict[str, dict[str, Any]] = {name: {} for name in _SLICE_NAMES}
        for file in sorted(primed_files):
            slice_name, path = _classify(pathlib.PurePosixPath(file))
            contents[slice_name][path] = None

        return {
            (f"{name}-{part_name}" if is_multi_part else name): models.Slice(
                contents=dict(sorted(paths.items()))
            )
            for name, paths in contents.items()
            if paths
        }
