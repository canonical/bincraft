#  This file is part of bincraft.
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

from pathlib import Path
from typing import Any

import craft_application
from craft_application.commands import TestCommand
from craft_cli import Dispatcher

from bincraft import Bincraft, const
from bincraft.application import APP_METADATA
from bincraft.commands import LintCommand
from bincraft.const import ProjectType

_COMMON_SERVICES: dict[str, str] = {
    "init": "SourceInitService",
}
"""Services used by Bincraft for either project type."""

_BIN_SERVICES: dict[str, str] = {
    "package": "BinPackageService",
    "lifecycle": "BinLifecycleService",
    "linter": "LinterService",
    "slice": "SliceService",
}
"""Services only used by Bincraft for Bincraft projects."""

_SOURCE_SERVICES: dict[str, str] = {
    "package": "SourcePackageService",
    "lifecycle": "SourceLifecycleService",
    "project": "SourceProjectService",
}
"""Services only used by Bincraft for Sourcecraft projects."""


def register_commands(app: craft_application.Application, mode: ProjectType) -> None:
    """Register extra commands for testcraft."""
    app.add_command_group("Lifecycle", [TestCommand], ordered=True)
    if mode != ProjectType.SOURCECRAFT:
        app.add_command_group("Lint", [LintCommand], ordered=True)


def _register_services(mode: const.ProjectType) -> None:
    """Register services depending on application mode."""
    service_module = "bincraft.services"

    def _register_group(group: dict[str, str]) -> None:
        nonlocal service_module
        for name, cls in group.items():
            craft_application.ServiceFactory.register(name, cls, module=service_module)

    _register_group(_COMMON_SERVICES)

    if mode == const.ProjectType.BINCRAFT:
        _register_group(_BIN_SERVICES)
    else:
        _register_group(_SOURCE_SERVICES)


def _create_app() -> Bincraft:
    """Create a Bincraft application instance."""
    mode = const.ProjectType.from_path(Path.cwd())
    _register_services(mode)
    services = craft_application.ServiceFactory(
        app=APP_METADATA  # type: ignore[call-arg]
    )

    app = Bincraft(app=APP_METADATA, services=services)
    register_commands(app, mode)
    return app


def get_app_info() -> tuple[Dispatcher, dict[str, Any]]:
    """Retrieve application info. Used by craft-cli's completion module."""
    app = _create_app()
    app._load_plugins()  # pyright: ignore[reportPrivateUsage]  # noqa: SLF001
    dispatcher = app._create_dispatcher()  # pyright: ignore[reportPrivateUsage]  # noqa: SLF001

    return dispatcher, app.app_config


def main() -> int:
    """Start up and run Bincraft."""
    app = _create_app()
    return app.run()
