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
"""Command-line interface entrypoint."""
import craft_application

from sourcecraft import Sourcecraft, SourcePackageService
from sourcecraft.application import APP_METADATA


def main() -> int:
    """Start up and run Sourcecraft."""
    services = craft_application.ServiceFactory(  # type: ignore[call-arg]
        app=APP_METADATA,
        PackageClass=SourcePackageService,
    )

    app = Sourcecraft(app=APP_METADATA, services=services)

    return app.run()
