# Copyright 2023-2025 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify it
# under the terms of the GNU General Public License version 3, as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful, but WITHOUT
# ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
# SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
# See the GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License along
# with this program.  If not, see <http://www.gnu.org/licenses/>.
"""Configuration for general pytest tests."""

import pathlib
from itertools import chain

import bincraft.application
import craft_application
import pytest
from bincraft.services import BinPackageService, LinterService
from craft_parts import errors
from craft_parts.utils import os_utils


@pytest.fixture
def app_metadata():
    return bincraft.application.APP_METADATA


def is_ubuntu_series(series: str) -> bool:
    """Return true if the current platform is the given Ubuntu series."""
    release = os_utils.OsRelease()
    try:
        return release.id() == "ubuntu" and release.version_id() == series
    except errors.OsReleaseIdError:
        return False


jammy_only = pytest.mark.skipif(
    not is_ubuntu_series("22.04"), reason="platform must be ubuntu 22.04"
)

noble_only = pytest.mark.skipif(
    not is_ubuntu_series("24.04"), reason="platform must be ubuntu 24.04"
)

resolute_only = pytest.mark.skipif(
    not is_ubuntu_series("26.04"), reason="platform must be ubuntu 26.04"
)

_DISTRO_TO_MARK = {
    "22.04": jammy_only,
    "24.04": noble_only,
    "26.04": resolute_only,
    "devel": noble_only,
}


def source_directories():
    """A list of source directories to test for the current platform."""
    parent_dir = pathlib.Path(__file__).parent / "test-projects"

    return list(
        chain(
            *(
                [
                    pytest.param(path, marks=mark, id=f"{path.name}_{distro}")
                    for path in (parent_dir / distro).iterdir()
                ]
                for distro, mark in _DISTRO_TO_MARK.items()
            )
        )
    )


@pytest.fixture
def empty_project_dir(
    tmp_path: pathlib.Path,
    monkeypatch: pytest.MonkeyPatch,
) -> pathlib.Path:
    project_dir = tmp_path / "project"
    project_dir.mkdir()
    monkeypatch.chdir(project_dir)
    return project_dir


@pytest.fixture
def service_factory(
    app_metadata: craft_application.AppMetadata,
) -> craft_application.ServiceFactory:
    craft_application.ServiceFactory.register("package", BinPackageService)
    craft_application.ServiceFactory.register("linter", LinterService)

    return craft_application.ServiceFactory(app=app_metadata)


@pytest.fixture
def bincraft_app(
    app_metadata: craft_application.AppMetadata,
    service_factory: craft_application.ServiceFactory,
) -> bincraft.Bincraft:
    return bincraft.Bincraft(app_metadata, service_factory)
