#  This file is part of sourcecraft.
#
#  Copyright 2023-2025 Canonical Ltd.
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

import craft_platforms
import pytest
import pytest_mock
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
                craft_platforms.BuildInfo(
                    build_on=craft_platforms.DebianArchitecture.AMD64,
                    build_for=craft_platforms.DebianArchitecture.AMD64,
                    build_base=craft_platforms.DistroBase("ubuntu", "24.04"),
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
                craft_platforms.BuildInfo(
                    build_on=craft_platforms.DebianArchitecture.ARM64,
                    build_for=craft_platforms.DebianArchitecture.ARM64,
                    build_base=craft_platforms.DistroBase("ubuntu", "24.04"),
                    platform="arm64",
                ),
                craft_platforms.BuildInfo(
                    build_on=craft_platforms.DebianArchitecture.ARMHF,
                    build_for=craft_platforms.DebianArchitecture.ARM64,
                    build_base=craft_platforms.DistroBase("ubuntu", "24.04"),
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
                craft_platforms.BuildInfo(
                    build_on=craft_platforms.DebianArchitecture.AMD64,
                    build_for=craft_platforms.DebianArchitecture.AMD64,
                    build_base=craft_platforms.DistroBase("ubuntu", "24.04"),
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
                craft_platforms.BuildInfo(
                    build_on=craft_platforms.DebianArchitecture.AMD64,
                    build_for="all",
                    build_base=craft_platforms.DistroBase("ubuntu", "24.04"),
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
                craft_platforms.BuildInfo(
                    build_on=craft_platforms.DebianArchitecture.AMD64,
                    build_for="all",
                    build_base=craft_platforms.DistroBase("ubuntu", "24.04"),
                    platform="all",
                )
            ],
            id="all-implicit-build-for",
        ),
    ],
)
def test_build_planner_get_build_plan(
    platforms: dict[str, dict[str, str | list[str]]],
    expected_build_infos,
    build_plan_service,
    default_project,
    mocker: pytest_mock.MockerFixture,
):
    """Test build planner service."""
    project_data = default_project.model_dump()
    project_data.update({"platforms": platforms})

    # .plan() filters build plan to match current host architecture,
    # so we have to use an unfiltered plan to match all cases
    # build_plan_service._gen_exhaustive_build_plan
    actual_build_infos = build_plan_service._gen_exhaustive_build_plan(project_data)

    assert actual_build_infos == expected_build_infos


@pytest.mark.parametrize(
    "platforms",
    [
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
def test_build_on_all_invalid(
    platforms,
    default_project: SourceProject,
    project_service,
    build_plan_service,
    mocker: pytest_mock.MockerFixture,
):
    """`build-on: all` is invalid, even when build-for is valid."""
    project_dict = default_project.model_dump()
    project_dict.update({"platforms": platforms})
    mocker.patch.object(project_service, "_load_raw_project", return_value=project_dict)
    with pytest.raises(ValueError, match="'all' is not a valid DebianArchitecture"):
        _ = build_plan_service.plan()


def test_all_cannot_be_implicit_platform(
    default_project: SourceProject,
    project_service,
    build_plan_service,
    mocker: pytest_mock.MockerFixture,
):
    """`build-on: all` is invalid, even when build-for is valid."""
    project_dict = default_project.model_dump()
    project_dict.update({"platforms": {"all": None}})
    mocker.patch.object(project_service, "_load_raw_project", return_value=project_dict)
    with pytest.raises(
        ValueError, match="Input should be a valid dictionary or instance of Platform"
    ):
        _ = build_plan_service.plan()


def test_build_for_all_with_other(
    default_project: SourceProject,
    project_service,
    build_plan_service,
    mocker: pytest_mock.MockerFixture,
):
    platforms = {
        "platform1": {"build-on": ["amd64"], "build-for": ["all"]},
        "platform2": {"build-on": ["amd64"], "build-for": ["s390x"]},
    }
    project_dict = default_project.model_dump()
    project_dict.update({"platforms": platforms})
    mocker.patch.object(project_service, "_load_raw_project", return_value=project_dict)
    with pytest.raises(craft_platforms.AllOnlyBuildError) as error:
        _ = build_plan_service.plan()

    assert "build-for: all must be the only build-for architecture" in str(error.value)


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
