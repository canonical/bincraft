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
"""Main application class for bincraft."""

from __future__ import annotations

from craft_application import Application, AppMetadata, errors
from overrides import override  # type: ignore[reportUnknownVariableType]

from bincraft import lint, models

APP_METADATA = AppMetadata(
    name="bincraft",
    summary="Verify your sources",
    ProjectClass=models.SourceProject,
    source_ignore_patterns=["*.tar.xz", "*-generated.yaml"],
    always_repack=False,
    enable_build_slices=True,
    # replace 'latest' with '{version}' once bincraft is versioned (#181)
    docs_url="https://canonical-bincraft.readthedocs-hosted.com/en/latest",
)


class Bincraft(Application):
    """Bincraft application definition."""

    @override
    def _configure_services(self, provider_name: str | None) -> None:
        self.services.update_kwargs(
            "source_store",
            namespace="bin",
        )

        lint.register_linters(self.services.get("linter"))

        super()._configure_services(provider_name)

    def _get_build_base(self) -> str | None:
        """Get the project's build-base, if the project file exists."""
        try:
            yaml_data = self.services.get("project").get_raw()
        except errors.ProjectFileMissingError:
            return None

        return yaml_data.get("build-base") or yaml_data.get("base")
