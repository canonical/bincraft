# Copyright 2023 Canonical Ltd.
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
import pytest
import sourcecraft.application
from sourcecraft.models import SourceProject


@pytest.fixture()
def basic_project_dict():
    return {
        "name": "fake-project",
        "version": "0.0",
        "license": "GPL-3.0",
        "base": {"name": "ubuntu", "channel": "22.04"},
        "parts": {"fake-project": {"plugin": "nil"}},
    }


@pytest.fixture()
def basic_project(basic_project_dict):
    return SourceProject.unmarshal(basic_project_dict)


@pytest.fixture()
def app_metadata():
    return sourcecraft.application.APP_METADATA
