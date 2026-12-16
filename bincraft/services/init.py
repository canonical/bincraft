#  This file is part of bincraft.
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
"""Init service for bincraft."""

from __future__ import annotations

from typing import TYPE_CHECKING, Any

import craft_cli
from craft_application import services
from typing_extensions import override

from bincraft.init_profiles import fill_init_context

if TYPE_CHECKING:
    import pathlib


class SourceInitService(services.InitService):
    """Init service subclass for Bincraft."""

    _init_profile: str = "simple"

    @override
    def initialise_project(
        self,
        *,
        project_dir: pathlib.Path,
        project_name: str,
        template_dir: pathlib.Path,
        vcs: str = "git",
    ) -> None:
        self._init_profile = template_dir.name

        super().initialise_project(
            project_dir=project_dir,
            project_name=project_name,
            template_dir=template_dir,
            vcs=vcs,
        )

        init_profile = template_dir.name
        if init_profile != "simple":
            versioned_docs = self._app.versioned_docs_url
            reference_docs = f"{versioned_docs}/reference/profiles/{init_profile}"
            craft_cli.emit.message(
                f"Go to {reference_docs} to read more about the "
                f"{init_profile!r} profile."
            )

    @override
    def _get_context(self, name: str, *, project_dir: pathlib.Path) -> dict[str, Any]:
        context = super()._get_context(name, project_dir=project_dir)
        context["init_profile"] = self._init_profile
        context["project_dir"] = project_dir
        fill_init_context(context)
        return context
