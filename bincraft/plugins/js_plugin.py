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

"""The Bincraft JS plugin."""

from typing import Literal

from craft_parts.plugins import Plugin
from craft_parts.plugins.properties import PluginProperties
from typing_extensions import override


class JsPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the JS plugin."""

    plugin: Literal["js"] = "js"

    source: str  # pyright: ignore[reportGeneralTypeIssues]


class JsPlugin(Plugin):
    """Build an npm package into a bin.

    The published file set (what `npm pack` produces) is installed to
    /usr/share/nodejs/<name>, where <name> is the raw npm package name
    including any @scope. Entries from the package.json `bin` field become
    wrapper scripts in /usr/bin.

    Dependencies are never bundled: the payload contains no node_modules,
    and registry access is blocked during the build. At runtime, dependencies
    are expected to be present under /usr/share/nodejs, provided by the bins
    of the packages themselves.

    The node/npm toolchain is not installed by the plugin; declare it in the
    project file (for example via build-snaps).
    """

    properties_class = JsPluginProperties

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
        return {
            "NODE_ENV": "production",
            # An unreachable registry guarantees the build cannot silently
            # fetch (and thus vendor) anything.
            "npm_config_registry": "https://localhost:1",
        }

    @override
    def get_build_commands(self) -> list[str]:
        """Return a list of commands to run during the build step."""
        return [
            # npm pack ships exactly the published file set, so node_modules
            # can never leak into the payload.
            "PKG_NAME=$(node -p \"require('./package.json').name\")",
            'DEST="${CRAFT_PART_INSTALL}/usr/share/nodejs/${PKG_NAME}"',
            'mkdir -p "${DEST}"',
            "TARBALL=$(npm pack --silent | tail -1)",
            'tar -xzf "${TARBALL}" -C "${DEST}" --strip-components=1',
            'rm -f "${TARBALL}"',
            # npm tarballs keep the exec bit on bin scripts; executables are
            # not allowed under /usr/share (UNI201).
            'find "${DEST}" -type f -exec chmod a-x {} +',
            self._get_bin_wrappers_command(),
        ]

    @staticmethod
    def _get_bin_wrappers_command() -> str:
        """Shell that turns package.json `bin` entries into /usr/bin wrappers.

        The `bin` field is either a string (single command named after the
        package) or a map of command name to script; the node snippet
        normalizes both to name<TAB>target lines. Entries with a suspicious
        command name or a target escaping the package directory fail the
        build. The wrappers `exec node` on the target so that it stays the
        main module (`require.main === module` holds and `process.argv[1]`
        points at the real script).
        """
        return (
            'BIN_ENTRIES=$(node -e \'const p=require("./package.json");'
            "const b=p.bin;if(!b)process.exit(0);"
            'const path=require("path");'
            'const m=(typeof b==="string")?{[p.name.split("/").pop()]:b}:b;'
            "for(const k in m){"
            "const t=path.normalize(m[k]);"
            "if(!/^[A-Za-z0-9._-]+$/.test(k)"
            "||path.isAbsolute(t)"
            '||t.split("/")[0]===".."){'
            'console.error("invalid bin entry: "+k+" -> "+m[k]);process.exit(1)}'
            'process.stdout.write(k+"\\t"+t+"\\n")}\')\n'
            "printf '%s\\n' \"$BIN_ENTRIES\""
            " | while IFS=\"$(printf '\\t')\" read -r name target; do\n"
            '    [ -n "$name" ] || continue\n'
            '    mkdir -p "${CRAFT_PART_INSTALL}/usr/bin"\n'
            '    wrapper="${CRAFT_PART_INSTALL}/usr/bin/${name}"\n'
            '    printf \'#!/bin/sh\\nexec node "/usr/share/nodejs/%s/%s" "$@"\\n\''
            ' "${PKG_NAME}" "${target}" > "${wrapper}"\n'
            '    chmod 755 "${wrapper}"\n'
            "  done"
        )
