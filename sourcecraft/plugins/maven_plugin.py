#  This file is part of sourcecraft.
#
#  Copyright 2025 Canonical Ltd.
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
"""Sourcecraft Maven Plugin."""

import pathlib

from craft_parts.plugins.maven_plugin import MavenPlugin as PartsMavenPlugin
from overrides import override  # type: ignore[reportUnknownVariableType]


class MavenPlugin(PartsMavenPlugin):
    """Sourcecraft Maven Plugin."""

    @override
    def _get_deploy_dir(self) -> pathlib.Path | None:
        return self._part_info.part_install_dir

    @override
    def _get_extra_maven_commands(self, settings_path: pathlib.Path) -> list[str]:
        return [
            "# Deploy the project in the final payload",
            f"{self._maven_executable} -s {settings_path} deploy",
            "# Remove checksums on deployed artifacts, since they'll need to be modified",
            (
                # Delete the generated checksum files, because consuming these artifacts
                # with the maven-use plugin will require changing the pom
                # (so the checksum won't match).
                f"find {self._part_info.part_install_dir / 'maven-use'} "
                r"\( -name '*.md5' -o -name '*.sha1' \) "
                "-delete"
            ),
        ]
