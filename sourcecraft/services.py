#  This file is part of sourcecraft.
#
#  Copyright 2023 Canonical Ltd.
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
"""Services for sourcecraft."""
from __future__ import annotations

import pathlib
import tarfile
from typing import cast

from craft_application import AppMetadata, services

from sourcecraft import models


class SourcePackageService(services.PackageService):
    """Package service subclass for Sourcecraft."""

    def __init__(
        self,
        app: AppMetadata,
        project: models.SourceProject,
        *,
        work_dir: pathlib.Path,
        prime_dir: pathlib.Path,
    ) -> None:
        super().__init__(app, project)
        self._work_dir = work_dir
        self._prime_dir = prime_dir

    def pack(self, dest: pathlib.Path) -> list[pathlib.Path]:
        """Create one or more packages as appropriate.

        :param dest: Directory into which to write the package(s).
        :returns: A list of paths to created packages.
        """
        project = cast(models.SourceProject, self._project)
        source_part = project.source_part or project.name
        source_part_directory = self._work_dir / "parts" / source_part / "src"
        self.write_metadata(self._prime_dir)

        source_package_name = f"{self._project.name}_{self._project.version}.tar.xz"
        with tarfile.open(dest / source_package_name, mode="w:xz") as tar:
            tar.add(source_part_directory, arcname=".", recursive=True)
            tar.add(self._prime_dir / "metadata.yaml", arcname="metadata.yaml")
        return [dest / source_package_name]

    @property
    def metadata(self) -> models.SourceMetadata:
        """Generate the source.yaml model for the output file."""
        project = cast(models.SourceProject, self._project)
        return models.SourceMetadata(
            name=project.name,
            version=project.version,
            base=project.base,
        )
