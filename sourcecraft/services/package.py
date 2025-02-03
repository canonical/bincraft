#  This file is part of sourcecraft.
#
#  Copyright 2023-2024 Canonical Ltd.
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
"""Package service for sourcecraft."""

from __future__ import annotations

import pathlib
import tarfile
from typing import cast

from craft_application import AppMetadata, services
from craft_application.models import BuildInfo

from sourcecraft import models


class SourcePackageService(services.PackageService):
    """Package service subclass for Sourcecraft."""

    def __init__(
        self,
        app: AppMetadata,
        project: models.SourceProject,
        services: services.ServiceFactory,
        *,
        build_plan: list[BuildInfo],
    ) -> None:
        super().__init__(app=app, services=services, project=project)
        self._platform = build_plan[0].platform
        self._build_for = build_plan[0].build_for

    def pack(self, prime_dir: pathlib.Path, dest: pathlib.Path) -> list[pathlib.Path]:
        """Create one or more packages as appropriate.

        :param dest: Directory into which to write the package(s).
        :returns: A list of paths to created packages.
        """
        self.write_metadata(prime_dir)

        binary_package_name = (
            f"{self._project.name}_{self._project.version}_{self._platform}.tar.xz"
        )
        with tarfile.open(dest / binary_package_name, mode="w:xz") as tar:
            tar.add(prime_dir, arcname=".", recursive=True)
        return [dest / binary_package_name]

    @property
    def metadata(self) -> models.SourceMetadata:
        """Generate the metadata.yaml model for the output file."""
        project = cast(models.SourceProject, self._project)
        return models.SourceMetadata(
            name=project.name,
            version=cast(str, project.version),
            base=project.base,
            architecture=self._build_for,
            summary=project.summary,
            description=project.description,
            title=project.title,
            contact=project.contact,
            license=project.license,
        )
