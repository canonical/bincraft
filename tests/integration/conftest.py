# Copyright 2023-2024 Canonical Ltd.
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

import pytest
import sourcecraft.application
from craft_parts import errors
from craft_parts.utils import os_utils


@pytest.fixture()
def app_metadata():
    return sourcecraft.application.APP_METADATA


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


def source_directories():
    """A list of source directories to test for the current platform."""
    parent_dir = pathlib.Path(__file__).parent / "test-projects"

    return (
        [
            pytest.param(path, marks=jammy_only, id=path.name)
            for path in (parent_dir / "22.04").iterdir()
        ]
        + [
            pytest.param(path, marks=noble_only, id=path.name)
            for path in (parent_dir / "24.04").iterdir()
        ]
        + [
            pytest.param(path, marks=noble_only, id=path.name)
            for path in (parent_dir / "devel").iterdir()
        ]
    )
