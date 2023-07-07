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
"""Configuration for sourcecraft unit tests."""
import pathlib

import pytest


@pytest.fixture()
def fake_project_dir(basic_project, fs):
    root_dir = pathlib.Path("/root/project")
    fs.makedirs(root_dir)
    fs.makedir(root_dir / "prime")
    fs.makedirs(root_dir / "parts/fake-project/src")
    basic_project.to_yaml_file(pathlib.Path("/root/project/sourcecraft.yaml"))
    return root_dir
