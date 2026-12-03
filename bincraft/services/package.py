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
from craft_application.services.package import package_file
from typing_extensions import override

from bincraft import models

if TYPE_CHECKING:
    import bincraft.services


class BasePackageService(services.PackageService):
    """Package service subclass for Bincraft."""

    def get_artifacts(self) -> dict[str | None, pathlib.Path]:
        """Return the output artifact path for the current build."""
        return {None: self.output_dir / self._binary_package_name()}

    @package_file("metadata.yaml", partition_re="default")
    def _get_metadata_yaml(self, partition: str | None = None) -> str:  # noqa: ARG002
        """Generate the package metadata file."""
        return self.metadata.to_yaml_string()

    @override
    def _prime_dir_for(self, partition_name: str | None) -> pathlib.Path:
        # Craft application assumes that when an app makes multiple artifacts, each
        # artifact will be associated with a partition. Bincraft doesn't use partitions
        # and the slice file isn't associated with one, so we have to override this
        # function to always return the default prime dir.
        return self._services.get("lifecycle").prime_dir

    def _pack(self, *, name: str | None = None, path: pathlib.Path) -> None:  # noqa: ARG002
        """Pack the primed contents into a compressed tarball."""
        subprocess.run(
            [
                "tar",
                "--directory",
                self._services.get("lifecycle").prime_dir.resolve(),
                "--create",
                "--use-compress-program",
                "xz --threads=0",
                "--file",
                path.resolve(),
                ".",
            ],
            check=True,
        )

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

    def _binary_package_name(self) -> str:
        """Build the output tarball name for the current build."""
        project = self._services.get("project").get()
        build_plan = self._services.get("build_plan").plan()[0]
        return f"{project.name}_{project.version}_{build_plan.platform}.tar.xz"


class SourcePackageService(BasePackageService):
    """Package service class for Sourcecraft projects."""


class BinPackageService(BasePackageService):
    """Package service class for Bincraft projects."""

    @override
    def get_artifacts(self) -> dict[str | None, pathlib.Path]:
        """Return the output artifact paths for the current build."""
        artifacts = super().get_artifacts()
        project_name = self._services.get("project").get().name

        # This is a mapping of partition names to artifacts. Since the default (None)
        # partition is already used, we use an arbitrary key name for the slice file.
        artifacts["slice"] = self.output_dir / f"{project_name}-generated.yaml"
        return artifacts

    @override
    def _pack(self, *, name: str | None = None, path: pathlib.Path) -> None:
        if name == "slice":
            slice_service = cast(
                "bincraft.services.SliceService", self._services.get("slice")
            )
            # The file of an earlier pack must not outlive a failure to generate
            # this one: it would describe other contents than the new archive,
            # and the next pack would find the bin already packed.
            path.unlink(missing_ok=True)
            slice_service.generate_package_slices_file(path)
            return

        # Lint the primed contents before packing.
        linter_svc = cast(
            "bincraft.services.LinterService", self._services.get("linter")
        )
        prime_dir = self._services.get("lifecycle").prime_dir
        linter_svc.pre([prime_dir])
        linter_svc.post([prime_dir])

        super()._pack(name=name, path=path)
