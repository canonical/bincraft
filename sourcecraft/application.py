#  This file is part of sourcecraft.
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
"""Main application class for sourcecraft."""

from __future__ import annotations

from typing import TYPE_CHECKING

from craft_application import Application, AppMetadata, errors
from overrides import override  # type: ignore[reportUnknownVariableType]

from sourcecraft import models

if TYPE_CHECKING:
    from craft_parts.plugins.plugins import PluginType

APP_METADATA = AppMetadata(
    name="sourcecraft",
    summary="Verify your sources",
    ProjectClass=models.SourceProject,
    source_ignore_patterns=["*.tar.xz"],
    # replace 'latest' with '{version}' once sourcecraft is versioned (#181)
    docs_url="https://canonical-sourcecraft.readthedocs-hosted.com/en/latest",
)


class Sourcecraft(Application):
    """Sourcecraft application definition."""

    @override
    def _configure_services(self, provider_name: str | None) -> None:
        self.services.update_kwargs(
            "source_store",
            namespace="bin",
        )

        super()._configure_services(provider_name)

    @override
    def _get_app_plugins(self) -> dict[str, PluginType]:
        """Get the plugins for this application.

        Should be overridden by applications that need to register plugins at startup.
        """
        from sourcecraft.plugins import get_plugins

        build_base = self._get_build_base()
        return get_plugins(build_base)

    def _get_build_base(self) -> str | None:
        """Get the project's build-base, if the project file exists."""
        try:
            yaml_data = self.services.get("project").get_raw()
        except errors.ProjectFileMissingError:
            return None

        return yaml_data.get("build-base") or yaml_data.get("base")
