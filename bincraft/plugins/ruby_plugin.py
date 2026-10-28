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

"""The Bincraft Ruby plugin."""

from __future__ import annotations

import pathlib
import textwrap
from typing import TYPE_CHECKING, Literal

from craft_parts.plugins import validator
from craft_parts.plugins.properties import PluginProperties
from typing_extensions import override

from bincraft.plugins.base_plugin import BincraftPlugin

if TYPE_CHECKING:
    from bincraft import models

# Where Debian-derived distributions install architecture-independent gems,
# and the only gem directory that the stock `ruby` package searches besides
# the interpreter's own.
GEM_PREFIX = "/usr/share/rubygems-integration/all"


class RubyPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the Ruby plugin."""

    plugin: Literal["ruby"] = "ruby"

    source: str


class RubyPluginEnvironmentValidator(validator.PluginEnvironmentValidator):
    """Check the execution environment for the Ruby plugin."""

    @override
    def validate_environment(
        self, *, part_dependencies: list[str] | None = None
    ) -> None:
        """Ensure the environment has a Ruby interpreter and RubyGems.

        :param part_dependencies: A list of the parts this part depends on.
        :raises PluginEnvironmentValidationError: If ruby or gem are missing.
        """
        for dependency in ("ruby", "gem"):
            self.validate_dependency(
                dependency=dependency,
                plugin_name="ruby",
                part_dependencies=part_dependencies,
            )


class RubyPlugin(BincraftPlugin):
    """Build a gem into a bin.

    The part's gemspec is packaged with `gem build` and installed with
    `gem install --local` under /usr/share/rubygems-integration/all, the
    directory where the distribution's RubyGems looks for gems. Executables
    declared by the gemspec become RubyGems stubs in /usr/bin.

    Dependencies are never bundled: `gem install --local` resolves them from
    gems already present in the build environment (the distribution's gem
    directories and the parts staged before this one) and fails the build if
    one is missing. At runtime, dependencies are expected at the same
    location, provided by the bins of the gems themselves.

    The ruby/gem toolchain is not installed by the plugin; declare it in the
    project file (for example via build-packages).
    """

    properties_class = RubyPluginProperties
    validator_class = RubyPluginEnvironmentValidator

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
            # Where `gem install` writes; `--install-dir` would do the same
            # but makes RubyGems ignore GEM_PATH when resolving dependencies.
            "GEM_HOME": f"${{CRAFT_PART_INSTALL}}{GEM_PREFIX}",
            # Setting GEM_PATH replaces the distribution's defaults rather
            # than extending them, so they are spelled out again.
            "GEM_PATH": (
                f"${{CRAFT_STAGE}}{GEM_PREFIX}:"
                "$(ruby -e 'print Gem.default_path.join(\":\")')"
            ),
        }

    @override
    def get_build_commands(self) -> list[str]:
        """Return a list of commands to run during the build step."""
        gem_home = f"${{CRAFT_PART_INSTALL}}{GEM_PREFIX}"
        bin_dir = "${CRAFT_PART_INSTALL}/usr/bin"
        return [
            textwrap.dedent("""\
                set -- *.gemspec
                if [ "$#" -ne 1 ] || ! [ -f "$1" ]; then
                    echo "expected exactly one gemspec in the source, found: $*" >&2
                    exit 1
                fi
                GEMSPEC="$1"
                """).rstrip(),
            # The source tree is never installed as-is: `gem build` ships
            # exactly the gemspec's file list, so stray files cannot leak
            # into the payload.
            'GEM_FILE="${CRAFT_PART_BUILD}/$(basename "${GEMSPEC}" .gemspec).gem"',
            'gem build "${GEMSPEC}" --output "${GEM_FILE}"',
            # --local keeps the build offline; a dependency that is not
            # already installed fails the build instead of being fetched.
            f'gem install --local --no-document --bindir "{bin_dir}" "${{GEM_FILE}}"',
            'rm -f "${GEM_FILE}"',
            textwrap.dedent(f"""\
                if [ -n "$(ls -A "{gem_home}/extensions" 2>/dev/null)" ]; then
                    echo "gems with native extensions are not supported" >&2
                    exit 1
                fi"""),
            # RubyGems keeps a copy of the .gem archive and creates empty
            # bookkeeping directories, neither of which belongs in a bin.
            f'rm -rf "{gem_home}/cache"',
            f'find "{gem_home}" -mindepth 1 -type d -empty -delete',
            # Gem payloads keep the exec bit on their scripts; executables
            # are not allowed under /usr/share (UNI201).
            f'find "{gem_home}" -type f -exec chmod a-x {{}} +',
            # The stubs are written with the build host's interpreter path
            # (for example /usr/bin/ruby3.3), not the stable name.
            textwrap.dedent(f"""\
                if [ -d "{bin_dir}" ]; then
                    for f in "{bin_dir}"/*; do
                        if [ -f "$f" ] && ! [ -L "$f" ] && head -n 1 "$f" | grep -q "ruby"; then
                            sed -i '1s|.*|#!/usr/bin/ruby|' "$f"
                        fi
                    done
                fi"""),
        ]

    @override
    @classmethod
    def get_slices(
        cls, primed_files: set[pathlib.Path], part_name: str, *, is_multi_part: bool
    ) -> dict[str, models.Slice]:
        return {}
