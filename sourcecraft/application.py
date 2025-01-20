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
"""Main application class for sourcecraft."""

from craft_application import Application, AppMetadata
from overrides import override  # type: ignore[reportUnknownVariableType]

from sourcecraft import models

APP_METADATA = AppMetadata(
    name="sourcecraft",
    summary="Verify your sources",
    ProjectClass=models.SourceProject,
    BuildPlannerClass=models.BuildPlanner,
    # replace 'latest' with '{version}' once sourcecraft is versioned (#181)
    docs_url="https://canonical-sourcecraft.readthedocs-hosted.com/en/latest",
)


class Sourcecraft(Application):
    """Sourcecraft application definition."""

    @override
    def _configure_services(self, provider_name: str | None) -> None:
        self.services.update_kwargs(
            "package",
            build_plan=self._build_plan,
        )

        self.services.update_kwargs(
            "source_store",
            namespace="bin",
        )

        super()._configure_services(provider_name)
