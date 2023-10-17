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
"""Source project model tests."""
import pytest
from craft_providers import bases
from sourcecraft.models.project import SourceProject


@pytest.mark.parametrize(
    ("name", "channel"),
    [
        ("ubuntu", "22.04"),
        ("ubuntu", "devel"),
    ],
)
def test_source_base(name, channel):
    project = SourceProject.unmarshal(
        {
            "name": "fake-project",
            "version": "0.0",
            "summary": "fake summary",
            "description": "fake description",
            "license": "GPL-2.0-only",
            "parts": {"fake-project": {"plugin": "nil"}},
            "base": {"name": name, "channel": channel},
        }
    )

    assert project.effective_base == bases.BaseName(name, channel)
