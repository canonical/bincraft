#  This file is part of bincraft.
#
#  Copyright 2023-2025 Canonical Ltd.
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
"""Package service for bincraft."""

from __future__ import annotations

import pathlib
import subprocess
from typing import TYPE_CHECKING, cast

from craft_application import services
from typing_extensions import override

from bincraft import models

if TYPE_CHECKING:
    import bincraft.services


class BasePackageService(services.PackageService):
    """Package service subclass for Bincraft."""

    def pack(self, prime_dir: pathlib.Path, dest: pathlib.Path) -> list[pathlib.Path]:
        """Create one or more packages as appropriate.

        :param dest: Directory into which to write the package(s).
        :returns: A list of paths to created packages.
        """
        self.write_metadata(prime_dir)
        project = self._services.get("project").get()
        build_plan = self._services.get("build_plan").plan()[0]

        binary_package_name = (
            f"{project.name}_{project.version}_{build_plan.platform}.tar.xz"
        )
        subprocess.run(
            [
                "tar",
                "--directory",
                prime_dir.resolve(),
                "--create",
                "--use-compress-program",
                "xz --threads=0",
                "--file",
                (dest / binary_package_name).resolve(),
                ".",
            ],
            check=True,
        )
        return [dest / binary_package_name]

    @property
    def metadata(self) -> models.SourceMetadata:
        """Generate the metadata.yaml model for the output file."""
        project = cast(models.SourceProject, self._services.get("project").get())
        build_plan = self._services.get("build_plan").plan()[0]
        return models.SourceMetadata(
            name=project.name,
            version=cast(str, project.version),
            base=project.base,
            architecture=build_plan.build_for,
            summary=project.summary,
            description=project.description,
            title=project.title,
            contact=project.contact,
            license=project.license,
        )


class SourcePackageService(BasePackageService):
    """Package service class for Sourcecraft projects."""


class BinPackageService(BasePackageService):
    """Package service class for Bincraft projects."""

    @override
    def pack(self, prime_dir: pathlib.Path, dest: pathlib.Path) -> list[pathlib.Path]:
        # Lint the artifact before packing
        linter_svc = cast(
            "bincraft.services.LinterService", self._services.get("linter")
        )
        linter_svc.pre([prime_dir])
        linter_svc.post([prime_dir])

        return super().pack(prime_dir, dest)
