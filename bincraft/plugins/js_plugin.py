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

# Both scripts are passed to `node -e` inside single quotes, so they must not
# contain any single-quote character.

_PKG_NAME_SCRIPT = r"""
const n = require("./package.json").name;
if (!/^(@[A-Za-z0-9._-]+\/)?[A-Za-z0-9._-]+$/.test(n)) {
  console.error("invalid package name: " + JSON.stringify(n));
  process.exit(1);
}
process.stdout.write(n);
""".strip()

_BIN_WRAPPERS_SCRIPT = r"""
const fs = require("fs");
const path = require("path");
const p = require("./package.json");
const fail = (msg) => {
  console.error(msg);
  process.exit(1);
};
if (p.bin) {
  const install = process.env.CRAFT_PART_INSTALL;
  const share = path.join(install, "usr/share/nodejs", p.name);
  const binDir = path.join(install, "usr/bin");
  const entries =
    typeof p.bin === "string" ? {[p.name.split("/").pop()]: p.bin} : p.bin;
  for (const [name, raw] of Object.entries(entries)) {
    if (!/^[A-Za-z0-9._-]+$/.test(name) || name === "." || name === "..") {
      fail("invalid bin name: " + JSON.stringify(name));
    }
    const target = path.normalize(String(raw));
    if (
      !/^[A-Za-z0-9._\/@-]+$/.test(target) ||
      path.isAbsolute(target) ||
      target.split("/")[0] === ".."
    ) {
      fail("invalid bin target: " + JSON.stringify(raw));
    }
    const installed = path.join(share, target);
    if (!fs.existsSync(installed) || !fs.statSync(installed).isFile()) {
      fail("bin target is not a file in the published file set: " + target);
    }
    const head = fs.readFileSync(installed).subarray(0, 256);
    let runner = "node";
    if (head[0] === 0x23 && head[1] === 0x21) {
      const line = head.toString("utf8").split("\n")[0].slice(2).trim();
      if (!/^[A-Za-z0-9._\/ -]+$/.test(line)) {
        fail("unsupported shebang in " + target + ": " + line);
      }
      runner = line;
    } else if (head.includes(0)) {
      fail("bin target is not a script: " + target);
    }
    const wrapper =
      "#!/bin/sh\n" +
      "export NODE_PATH=\"/usr/share/nodejs${NODE_PATH:+:$NODE_PATH}\"\n" +
      "exec " + runner +
      " \"/usr/share/nodejs/" + p.name + "/" + target + "\" \"$@\"\n";
    fs.mkdirSync(binDir, {recursive: true});
    fs.writeFileSync(path.join(binDir, name), wrapper);
    fs.chmodSync(path.join(binDir, name), 0o755);
  }
}
""".strip()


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
    of the packages themselves; the generated wrappers set NODE_PATH so that
    they resolve there under stock upstream Node (CommonJS).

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
            # The name lands in filesystem paths and in wrapper scripts, so
            # anything outside the npm name grammar fails the build.
            f"PKG_NAME=$(node -e '{_PKG_NAME_SCRIPT}')",
            'DEST="${CRAFT_PART_INSTALL}/usr/share/nodejs/${PKG_NAME}"',
            'mkdir -p "${DEST}"',
            # npm pack ships exactly the published file set, so node_modules
            # can never leak into the payload.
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
        """Node script that turns package.json `bin` entries into wrappers.

        The `bin` field is either a string (single command named after the
        package) or a map of command name to script. The wrappers are written
        directly with fs.writeFileSync — nothing package-controlled ever
        passes through a shell parser — and both the command name and the
        normalized target must match a strict charset, so entries that try to
        smuggle path escapes or control characters fail the build.

        The wrapper sets NODE_PATH so that dependencies at their FHS location
        resolve under stock upstream Node (CommonJS), then execs the target
        so it stays the main module (`require.main === module` holds and
        `process.argv[1]` points at the real script). Targets are inspected
        in the installed payload: a shebang names the interpreter to invoke
        (payload files carry no exec bit, so the wrapper calls it
        explicitly), anything else runs under `node`, and native binaries are
        rejected.
        """
        return f"node -e '{_BIN_WRAPPERS_SCRIPT}'"
