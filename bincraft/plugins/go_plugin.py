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
"""Bincraft Go Plugin."""

from overrides import override  # type: ignore[reportUnknownVariableType]

from craft_parts.plugins.go_plugin import GoPlugin as PartsGoPlugin


class GoPlugin(PartsGoPlugin):
    """Bincraft Go Plugin.

    Extends the craft-parts Go plugin to also install the module source tree
    to the Debian-standard path (``/usr/share/gocode/src/<module-path>``),
    matching the layout of ``golang-*-dev`` packages.
    """

    @override
    def get_build_commands(self) -> list[str]:
        """Return build commands that compile the module and install its source."""
        install_dir = self._part_info.part_install_dir
        return [
            *super().get_build_commands(),
            # Determine the module import path from go.mod at build time.
            "MODULE_PATH=$(go list -m)",
            f'mkdir -p "{install_dir}/usr/share/gocode/src/$MODULE_PATH"',
            # Copy the full source tree, preserving timestamps and using hard-links
            # where possible (matching the dump plugin's approach).
            (
                f'cp --archive --link --no-dereference . '
                f'"{install_dir}/usr/share/gocode/src/$MODULE_PATH"'
            ),
        ]
