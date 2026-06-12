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
"""Unit tests for the command line."""

from pathlib import Path

import craft_platforms
import pytest
from bincraft import Bincraft, cli
from bincraft import services as source_services
from bincraft.application import APP_METADATA
from bincraft.cli import register_commands
from bincraft.const import ProjectType
from bincraft.plugins import get_plugin_group
from craft_application import ServiceFactory


def test_services():
    app = cli._create_app()
    services = app.services

    assert services.get_class("init") is source_services.SourceInitService
    assert services.get_class("lifecycle") is source_services.BinLifecycleService
    assert services.get_class("package") is source_services.SourcePackageService


@pytest.mark.parametrize(
    ("file_to_create", "expected_mode"),
    [
        ("bincraft.yaml", ProjectType.BINCRAFT),
        ("sourcecraft.yaml", ProjectType.SOURCECRAFT),
        (None, ProjectType.BINCRAFT),
    ],
    ids=["bincraft project", "sourcecraft project", "no project"],
)
def test_application_mode(tmp_path, monkeypatch, file_to_create, expected_mode):
    monkeypatch.chdir(tmp_path)
    if file_to_create:
        (tmp_path / file_to_create).touch()

    app = cli._create_app()

    arch = craft_platforms.DebianArchitecture.from_host()
    base_name = craft_platforms.DistroBase("ubuntu", "26.04")
    build_info = craft_platforms.BuildInfo("foo", arch, arch, base_name)

    # Check that the app's plugins are the correct ones for the mode
    plugins = app.services.get_class("lifecycle").get_plugin_group(build_info)
    assert plugins == get_plugin_group(str(base_name), expected_mode)


@pytest.mark.parametrize(
    ("file_to_create", "expected_mode"),
    [
        ("bincraft.yaml", ProjectType.BINCRAFT),
        ("sourcecraft.yaml", ProjectType.SOURCECRAFT),
        (None, ProjectType.BINCRAFT),
    ],
    ids=["bincraft project", "sourcecraft project", "no project"],
)
def test_command_groups_by_app_mode(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    file_to_create: str,
    expected_mode: ProjectType,
) -> None:
    """Check that the detected project mode properly sets the app command groups."""
    monkeypatch.chdir(tmp_path)
    if file_to_create:
        (tmp_path / file_to_create).touch()

    manually_made_app = Bincraft(
        app=APP_METADATA, services=ServiceFactory(app=APP_METADATA)
    )
    register_commands(manually_made_app, expected_mode)

    actual_app = cli._create_app()

    assert actual_app.command_groups == manually_made_app.command_groups
