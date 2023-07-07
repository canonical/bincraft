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
"""Main application class for sourcecraft."""

from craft_application import Application, AppMetadata

from sourcecraft import models

APP_METADATA = AppMetadata(
    name="sourcecraft",
    summary="Verify your sources",
    ProjectClass=models.SourceProject,
)


class Sourcecraft(Application):
    """Sourcecraft application definition."""

    def _configure_services(self) -> None:
        super()._configure_services()
        self.services.set_kwargs(
            "package",
            work_dir=self._work_dir,
            prime_dir=self.services.lifecycle.prime_dir,
        )
