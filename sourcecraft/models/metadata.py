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
"""metadata.yaml description for Sourcecraft output."""

from craft_application.models import BaseMetadata

from sourcecraft import const


class SourceMetadata(BaseMetadata):
    """Structure to hold metadata.yaml."""

    name: str
    version: str
    base: const.BaseStr
    architecture: str
    summary: str
    description: str
    license: str | None
    title: str | None
    contact: list[str] | None
