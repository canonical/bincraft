#  This file is part of sourcecraft.
#
#  Copyright 2023 Canonical Ltd.
#
#  This program is free software: you can redistribute it and/or modify it
#  under the terms of the GNU Lesser General Public License version 3, as
#  published by the Free Software Foundation.
#
#  This program is distributed in the hope that it will be useful, but WITHOUT
#  ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
#  SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
#  See the GNU General Public License for more details.
#
#  You should have received a copy of the GNU General Public License along
#  with this program.  If not, see <http://www.gnu.org/licenses/>.
"""Main application class for sourcecraft."""
import functools
import tarfile
from pathlib import Path
from typing import cast

from craft_application import Application
from overrides import override  # pyright: ignore[reportUnknownVariableType]

from .models import SourceMetadata, SourceProject
from .parts import SourcePartsLifecycle


class SourceCraft(Application):
    """Sourcecraft application definition."""

    @override
    def create_package(self) -> Path:
        """Create the final package from the prime directory.

        :returns: Path to created package.
        """
        # TODO: add support for platform
        platform = "__TODO__PLATFORM__"
        packaged_name = Path(
            f"{self.project.name}_{self.project.version}-{platform}.boss"
        )
        with tarfile.open(packaged_name, "w:xz") as tar:
            tar.add(self.parts_lifecycle.prime_dir, arcname=".")

        return packaged_name

    @override
    def generate_metadata(self) -> None:
        """Generate the metadata in the prime directory for the Application."""
        metadata = SourceMetadata(
            name=self.project.name, version=self.project.version, base=self.project.base
        )

        metadata_file = self.parts_lifecycle.prime_dir / "soss.yaml"
        metadata_file.write_text(
            metadata.yaml()  # pyright: ignore[reportUnknownMemberType]
        )

    @functools.cached_property
    @override
    def parts_lifecycle(
        self,
    ) -> SourcePartsLifecycle:  # pyright: ignore[reportIncompatibleVariableOverride]
        """Get a parts lifecycle specifically for Sourcecraft."""
        return SourcePartsLifecycle(
            self.project.parts,
            cache_dir=self.cache_dir,
            work_dir=Path.cwd(),
            base=self.project.effective_base,
        )

    @functools.cached_property  # pyright: ignore[reportIncompatibleVariableOverride]
    @override
    def project(self) -> SourceProject:
        """Get the Sourcecraft project metadata.

        This method exists primarily for type checking reasons.
        """
        return cast(SourceProject, super().project)
