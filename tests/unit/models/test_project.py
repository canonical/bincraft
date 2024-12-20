#  This file is part of sourcecraft.
#
#  Copyright 2023-2024 Canonical Ltd.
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

from typing import cast

import pydantic
import pytest
from craft_application.models import BuildInfo, BuildPlanner
from craft_providers import bases
from sourcecraft.models.project import SourceProject


@pytest.fixture(
    params=[
        "GPL-2.0",
        "MIT",
        "proprietary",
        None,
    ],
)
def valid_sourcecraft_license(request: pytest.FixtureRequest) -> str | None:
    return cast(str | None, request.param)


@pytest.mark.parametrize(
    ("base", "build_base"),
    [
        ("ubuntu@22.04", None),
        ("ubuntu@22.04", "ubuntu@22.04"),
        ("ubuntu@24.04", None),
        ("ubuntu@24.04", "ubuntu@24.04"),
        ("ubuntu@24.04", "devel"),
    ],
)
def test_source_base(base, build_base, valid_sourcecraft_license):
    project = SourceProject.unmarshal(
        {
            "name": "fake-project",
            "version": "0.0",
            "summary": "fake summary",
            "description": "fake description",
            "license": valid_sourcecraft_license,
            "platforms": {"arm64": None},
            "parts": {"fake-project": {"plugin": "nil"}},
            "base": base,
            "build-base": build_base,
        }
    )

    if build_base == "devel":
        assert project.effective_base == bases.BaseName("ubuntu", base)
    else:
        assert project.effective_base == bases.BaseName(*base.split("@"))


@pytest.mark.parametrize(
    ("platforms", "expected_build_infos"),
    [
        pytest.param(
            {"amd64": None},
            [
                BuildInfo(
                    build_on="amd64",
                    build_for="amd64",
                    base=bases.BaseName(name="ubuntu", version="24.04"),
                    platform="amd64",
                )
            ],
            id="single_platform_as_arch",
        ),
        pytest.param(
            {
                "arm64": {
                    "build-on": ["arm64", "armhf"],
                    "build-for": ["arm64"],
                },
            },
            [
                BuildInfo(
                    build_on="arm64",
                    build_for="arm64",
                    base=bases.BaseName(name="ubuntu", version="24.04"),
                    platform="arm64",
                ),
                BuildInfo(
                    build_on="armhf",
                    build_for="arm64",
                    base=bases.BaseName(name="ubuntu", version="24.04"),
                    platform="arm64",
                ),
            ],
            id="multiple_build_on",
        ),
        pytest.param(
            {
                "amd64v2": {
                    "build-on": ["amd64"],
                    "build-for": ["amd64"],
                },
            },
            [
                BuildInfo(
                    build_on="amd64",
                    build_for="amd64",
                    base=bases.BaseName(name="ubuntu", version="24.04"),
                    platform="amd64v2",
                )
            ],
            id="custom_platform_name",
        ),
        pytest.param(
            {
                "platform1": {
                    "build-on": ["amd64"],
                    "build-for": ["all"],
                },
            },
            [
                BuildInfo(
                    build_on="amd64",
                    build_for="all",
                    base=bases.BaseName(name="ubuntu", version="24.04"),
                    platform="platform1",
                )
            ],
            id="all",
        ),
        pytest.param(
            {
                "all": {
                    "build-on": ["amd64"],
                },
            },
            [
                BuildInfo(
                    build_on="amd64",
                    build_for="all",
                    base=bases.BaseName(name="ubuntu", version="24.04"),
                    platform="all",
                )
            ],
            id="all-implicit-build-for",
        ),
    ],
)
def test_build_planner_get_build_plan(platforms, expected_build_infos):
    """Test `get_build_plan()` function with different platforms."""
    planner = BuildPlanner.model_validate(
        {"name": "test", "base": "ubuntu@24.04", "platforms": platforms}
    )

    actual_build_infos = planner.get_build_plan()

    assert actual_build_infos == expected_build_infos


@pytest.mark.parametrize(
    "platforms",
    [
        pytest.param(
            {"all": None},
            id="build-on-all-implicit",
        ),
        pytest.param(
            {"platform1": {"build-on": ["all"], "build-for": ["s390x"]}},
            id="build-on-all-build-for-other",
        ),
        pytest.param(
            {"platform1": {"build-on": ["all"], "build-for": ["all"]}},
            id="build-on-all-build-for-all",
        ),
    ],
)
def test_build_on_all_invalid(platforms):
    """`build-on: all` is invalid, even when build-for is valid."""
    with pytest.raises(pydantic.ValidationError) as error:
        BuildPlanner.model_validate(
            {"name": "test", "base": "ubuntu@24.04", "platforms": platforms}
        )

    assert "'all' cannot be used for 'build-on'" in str(error.value)


def test_build_for_all_with_other():
    with pytest.raises(pydantic.ValidationError) as error:
        BuildPlanner.model_validate(
            {
                "name": "test",
                "base": "ubuntu@24.04",
                "platforms": {
                    "platform1": {"build-on": ["amd64"], "build-for": ["all"]},
                    "platform2": {"build-on": ["amd64"], "build-for": ["s390x"]},
                },
            }
        )

    assert (
        "one of the platforms has 'all' in 'build-for', but there are 2 platforms"
    ) in str(error.value)


@pytest.mark.parametrize(
    ("contact", "expected_contact"),
    [
        pytest.param(
            "https://contact.url.localhost",
            ["https://contact.url.localhost"],
            id="single-url",
        ),
        pytest.param("fake-mail@localhost", ["fake-mail@localhost"], id="single-email"),
        pytest.param(
            ["fake-mail@localhost", "another-fake-mail@localhost"],
            ["fake-mail@localhost", "another-fake-mail@localhost"],
            id="multiple-emails",
        ),
        pytest.param(
            ["https://contact.url.localhost", "https://another.url.localhost"],
            ["https://contact.url.localhost", "https://another.url.localhost"],
            id="multiple-urls",
        ),
        pytest.param(
            ["https://contact.url.localhost", "another-fake-mail@localhost"],
            ["https://contact.url.localhost", "another-fake-mail@localhost"],
            id="mixed",
        ),
        pytest.param(None, None, id="no-contact"),
    ],
)
def test_contact(
    contact: str | list[str] | None,
    expected_contact: list[str] | None,
):
    project = SourceProject.unmarshal(
        {
            "name": "fake-project",
            "version": "0.0",
            "summary": "fake summary",
            "description": "fake description",
            "license": None,
            "platforms": {"arm64": None},
            "parts": {"fake-project": {"plugin": "nil"}},
            "contact": contact,
            "base": "ubuntu@24.04",
        }
    )

    assert project.contact == expected_contact
