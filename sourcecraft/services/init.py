#  This file is part of sourcecraft.
#
#  Copyright 2025 Canonical Ltd.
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
"""Init service for sourcecraft."""

from __future__ import annotations

import pathlib
from typing import Any

from craft_application import services
from typing_extensions import override


class SourceInitService(services.InitService):
    """Init service subclass for Sourcecraft."""

    @override
    def _get_context(self, name: str, *, project_dir: pathlib.Path) -> dict[str, Any]:
        return super()._get_context(name, project_dir=project_dir)
