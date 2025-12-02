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
"""Lifecycle service for sourcecraft."""

from __future__ import annotations

from craft_application import services
from typing_extensions import override


class SourceLifecycleService(services.LifecycleService):
    """Lifecycle service subclass for Sourcecraft."""

    @override
    def setup(self) -> None:
        """Initialize the LifecycleManager with previously-set arguments."""
        # Configure extra args to the LifecycleManager
        project = self._services.get("project").get()
        base = project.effective_base
        usrmerged_by_default = True

        # Bases older than 26.04 do not get usermerged install dirs by default
        if base in ("ubuntu@22.04", "ubuntu@24.04"):
            usrmerged_by_default = False

        self._manager_kwargs.update(
            usrmerged_by_default=usrmerged_by_default,
        )

        super().setup()
