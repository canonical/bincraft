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
"""The Bincraft plugin that installs npm dependencies for a build."""

from __future__ import annotations

import pathlib
from typing import TYPE_CHECKING, Literal

from craft_parts.plugins.properties import PluginProperties
from typing_extensions import override

from bincraft.plugins.base_plugin import BincraftPlugin, SliceContext

if TYPE_CHECKING:
    from bincraft import models

STAGE_SUBDIR = "js-npm-deps"
"""Where the installed tree is staged. Keep in sync with NPM_DEPS_DIR in js/build.cjs."""

# Install scripts are code from the registry: they do not run.
_NPM_OPTIONS = "--ignore-scripts --no-audit --no-fund"


class JsNpmDepsPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the JS npm dependencies plugin."""

    plugin: Literal["js-npm-deps"] = "js-npm-deps"

    source: str


class JsNpmDepsPlugin(BincraftPlugin):
    """Install the npm dependencies of a package for the build of another part.

    This plugin is temporary. A bin gets its dependencies through
    ``build-slices`` or ``build-packages``. Too few npm build tools are available
    that way yet, so for now a part of this plugin may fetch them from an npm
    registry, and a part of the ``js`` plugin that comes after it links the
    devDependencies it finds there.

    The plugin runs ``npm ci``, or ``npm install`` when the source has no lock
    file, at the top of the source, and stages every ``node_modules`` directory
    under ``js-npm-deps/``, at the place it has in the source. Install scripts
    do not run. npm uses the registry it is configured with.

    Nothing of this part may reach the bin, so the part must set
    ``prime: ["-*"]``. It also needs a regular build environment with npm:
    it cannot use ``build-slices``, as no slice provides npm.
    """

    properties_class = JsNpmDepsPluginProperties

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
        return {}

    @override
    def get_build_commands(self) -> list[str]:
        """Return a list of commands to run during the build step."""
        install = (
            "if [ -f package-lock.json ] || [ -f npm-shrinkwrap.json ]; then\n"
            f"  npm ci {_NPM_OPTIONS}\n"
            "else\n"
            f"  npm install {_NPM_OPTIONS} --no-package-lock\n"
            "fi"
        )
        # A workspace installs most packages at its top and some in its members,
        # so each tree keeps its place.
        destination = f"${{CRAFT_PART_INSTALL}}/{STAGE_SUBDIR}"
        stage = (
            "find . -type d -name node_modules -prune -print0 |\n"
            '  while IFS= read -r -d "" dir; do\n'
            f'    mkdir -p "{destination}/$(dirname "${{dir}}")"\n'
            f'    cp -a "${{dir}}" "{destination}/${{dir}}"\n'
            "  done"
        )
        return [install, stage]

    @override
    @classmethod
    def get_slices(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        *,
        is_multi_part: bool,
        context: SliceContext,
    ) -> dict[str, models.Slice]:
        """Return no slices: nothing that this plugin installs belongs in a bin."""
        return {}
