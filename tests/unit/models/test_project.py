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
from craft_application.errors import CraftValidationError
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


@pytest.mark.parametrize(
    ("source_part", "parts"),
    [
        pytest.param(None, {"fake-project": {"plugin": "nil"}}, id="project-name"),
        pytest.param("my-part", {"my-part": {"plugin": "python"}}, id="given-name"),
    ],
)
def test_validate_source_part_success(basic_project_dict, source_part, parts):
    basic_project_dict["source_part"] = source_part
    basic_project_dict["parts"] = parts

    actual = SourceProject.validate_source_part(source_part, basic_project_dict)

    assert actual == source_part


@pytest.mark.parametrize(
    ("source_part", "parts", "msg"),
    [
        pytest.param(
            None, {}, "Source part not found: 'fake-project'", id="project-name"
        ),
        pytest.param(
            "my-part", {}, "Source part not found: 'my-part'", id="given-name"
        ),
    ],
)
def test_validate_source_part_error(basic_project_dict, source_part, parts, msg):
    basic_project_dict["source_part"] = source_part
    basic_project_dict["parts"] = parts

    with pytest.raises(CraftValidationError) as exc_info:
        SourceProject.validate_source_part(source_part, basic_project_dict)

    assert exc_info.value.args[0] == msg
