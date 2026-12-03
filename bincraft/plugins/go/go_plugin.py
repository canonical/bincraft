# -*- Mode:Python; indent-tabs-mode:nil; tab-width:4 -*-
#
# Copyright 2026 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU General Public License version 3 as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License
# along with this program.  If not, see <http://www.gnu.org/licenses/>.

"""The Bincraft Go plugin."""

from __future__ import annotations

import sys
from pathlib import Path
from typing import Any, Literal

from craft_parts.plugins.go_plugin import GoPluginEnvironmentValidator
from craft_parts.plugins.properties import PluginProperties
from typing_extensions import override

from bincraft import models
from bincraft.plugins.base_plugin import BincraftPlugin, SliceContext

# Filesystem hierarchy locations owned by this plugin.
GOCODE_SRC = "usr/share/gocode/src"
BIN_DIR = "usr/bin"

# Scratch space inside the part's build tree. The name starts with a dot so the
# go tool skips it when expanding ./... and when selecting module files.
_SCRATCH = ".bincraft"

# Linker flags with a multi-word value. GOFLAGS splits on whitespace and does
# not honour quoting, so these have to travel on the command line instead.
_LDFLAGS = "-bindnow"


class GoPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the Go plugin."""

    plugin: Literal["go"] = "go"

    source: str


class GoPlugin(BincraftPlugin):
    """Build a Go module into a bin.

    Every ``main`` package is compiled into ``BIN_DIR``. The module's own source
    is published to ``GOCODE_SRC/<module path>``.

    Dependencies are expected to be available at ``GOCODE_SRC`` and ``$CRAFT_STAGE/usr/share/gocode/src``.
    They are turned into a module proxy inside the build directory and consumed through
    ``GOPROXY``.
    """

    properties_class = GoPluginProperties
    validator_class = GoPluginEnvironmentValidator

    @override
    def get_build_snaps(self) -> set[str]:
        """Return a set of required snaps to install in the build environment."""
        return set()

    @override
    def get_build_packages(self) -> set[str]:
        """Return a set of required packages to install in the build environment."""
        return set()

    @override
    def get_build_environment(self) -> dict[str, str]:
        """Return a dictionary with the environment to use in the build step."""
        scratch = self._scratch_dir
        return {
            # Never fetch a toolchain over the network.
            "GOTOOLCHAIN": "local",
            # Offline builds must not consult the checksum database.
            "GOSUMDB": "off",
            # A go.work above the module root would resolve dependencies from
            # the workspace instead of GOPROXY.
            "GOWORK": "off",
            # Isolate the build from the host's Go cache, module cache, and GOPATH.
            "GOCACHE": str(scratch / "gocache"),
            "GOMODCACHE": str(scratch / "gomodcache"),
            "GOPATH": str(scratch / "gopath"),
            "GOTMPDIR": str(scratch / "gotmp"),
            # Compiled binaries land at their final location.
            "GOBIN": str(self._part_info.part_install_dir / BIN_DIR),
            "GOFLAGS": " ".join(self._go_flags()),
            # The proxy directory is populated by the build script itself,
            # before go install runs (see _proxy_commands()).
            "GOPROXY": f"file://{scratch / 'proxy'},off",
        }

    @override
    def get_build_commands(self) -> list[str]:
        """Return a list of commands to run during the build step."""
        install_dir = self._part_info.part_install_dir

        return [
            *self._scratch_setup_commands(),
            *self._proxy_commands(),
            *self._gosum_commands(),
            f'mkdir -p "{install_dir / BIN_DIR}"',
            (
                f'go install -p "{self._part_info.parallel_build_count}"'
                f' -ldflags "{_LDFLAGS}" ./...'
            ),
            *self._export_commands(),
        ]

    @property
    def _scratch_dir(self) -> Path:
        """Return the plugin's private working directory for this part."""
        return self._part_info.part_build_dir / _SCRATCH

    def _go_flags(self) -> list[str]:
        """Return the single-token build flags to publish through GOFLAGS."""
        return [
            # Reproducible output. Keeps the module graph in the binary, so
            # dependency scanners still work.
            "-trimpath",
            # Deterministic, and avoids depending on VCS state in a build copy.
            "-buildvcs=false",
            # The default -mod=readonly refuses to build once go.sum is gone
            # (see _gosum_commands()); -mod=mod lets go record the hashes of
            # the sources it actually built.
            "-mod=mod",
        ]

    def _scratch_setup_commands(self) -> list[str]:
        """Return the commands that create the plugin's private directories.

        Go creates GOCACHE and GOMODCACHE on demand but not GOTMPDIR, so all
        of them are made up front.
        """
        scratch = self._scratch_dir
        dirs = " ".join(
            f'"{scratch / name}"'
            for name in ("gocache", "gomodcache", "gopath", "gotmp")
        )
        return [f"mkdir -p {dirs}"]

    def _proxy_commands(self) -> list[str]:
        """Return the commands that build the module proxy from staged sources.

        Search order follows the filesystem hierarchy: slices cut into this
        part's own install directory, then the shared stage where sibling
        parts publish. GOPROXY's own trailing ``off`` (set in
        get_build_environment()) is what turns an unsatisfied import into a
        build failure rather than a download.
        """
        roots = (self._part_info.part_install_dir, self._part_info.stage_dir)
        scan = " ".join(f'"{root / GOCODE_SRC}"' for root in roots)
        require = self._part_info.part_build_subdir / "go.mod"
        out = self._scratch_dir / "proxy"
        return [
            (
                f'"{sys.executable}" -m bincraft.plugins.go.gomodproxy.proxy'
                f' --require "{require}" --out "{out}" --scan {scan}'
            )
        ]

    def _gosum_commands(self) -> list[str]:
        """Return the commands that drop the module's go.sum before the build.

        go.sum verification is independent of GOSUMDB: whenever an entry
        exists, go compares it against what GOPROXY served. The proxy serves
        archives repacked from staged sources, so their hash cannot match one
        recorded against an upstream download, and a committed go.sum fails
        the build. Dropping it lets go record the hashes of the sources that
        were actually built. GOPROXY's trailing ``off`` remains the guarantee
        that nothing is fetched to satisfy the missing entries.
        """
        return [f'rm -f "{self._part_info.part_build_subdir / "go.sum"}"']

    def _export_commands(self) -> list[str]:
        """Return the commands that publish this module's source into the payload."""
        src_root = self._part_info.part_install_dir / GOCODE_SRC
        return [
            f'mkdir -p "{src_root}"',
            (
                f'"{sys.executable}" -m bincraft.plugins.go.gomodproxy.export'
                f' . "{src_root}" "{self._scratch_dir}"'
            ),
        ]

    @override
    @classmethod
    def get_slices(
        cls,
        primed_files: set[Path],
        part_name: str,
        *,
        is_multi_part: bool,
        context: SliceContext,
    ) -> dict[str, models.Slice]:
        """Generate the slices for a Go part.

        Go parts generate bin and source slices, such as:

        slices:
          bin:
            contents:
              /usr/bin/go-lib:

          source:
            contents:
              /usr/share/gocode/src/go-lib.dev/**:
        """
        slices: dict[str, models.Slice] = {}

        # add bin slices
        bin_slice = f"bins-{part_name}" if is_multi_part else "bins"
        bin_contents: dict[str, Any] = {
            f"/{f}": None for f in sorted(primed_files) if f.is_relative_to(BIN_DIR)
        }
        if bin_contents:
            slices[bin_slice] = models.Slice(contents=bin_contents)

        # add source slices
        source_slice = f"source-{part_name}" if is_multi_part else "source"
        # if `usr/share/gocode/src/<module-path>/go.mod` was primed, then add
        #   `/usr/share/gocode/src/<module-path>`
        source_contents: dict[str, Any] = {
            f"/{f.parent}/**": None
            for f in sorted(primed_files)
            if f.is_relative_to(GOCODE_SRC) and f.name == "go.mod"
        }
        if source_contents:
            slices[source_slice] = models.Slice(contents=source_contents)

        return slices
