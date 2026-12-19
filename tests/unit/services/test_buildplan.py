#  This file is part of bincraft.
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
"""BuildPlanService tests for source projects."""

import re
from typing import Any

import craft_platforms
import pytest
import pytest_mock
from bincraft import models
from craft_application import errors, services
from craft_application.services import buildplan
from craft_cli.pytest_plugin import raises_craft_error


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
    expected_build_infos: list[craft_platforms.BuildInfo],
    build_plan_service: buildplan.BuildPlanService,
    default_project: models.SourceProject,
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
    ("platforms", "error"),
    [
        pytest.param(
            {"platform1": {"build-on": ["all"], "build-for": ["s390x"]}},
            "- 'all' cannot be used for 'build-on' (in field 'platforms.platform1.build-on', input: ['all'])",
            id="build-on-all-build-for-other",
        ),
        pytest.param(
            {"platform1": {"build-on": ["all"], "build-for": ["all"]}},
            "- 'all' cannot be used for 'build-on' (in field 'platforms.platform1.build-on', input: ['all'])",
            id="build-on-all-build-for-all",
        ),
        pytest.param(
            {"all": None},
            "- input should be a valid dictionary or instance of Platform (in field 'platforms.all', input: None)",
            id="platform-all",
        ),
    ],
)
def test_build_on_all_invalid(
    platforms: dict[str | None, Any],
    error: str,
    default_project: models.SourceProject,
    project_service: services.ProjectService,
    build_plan_service: buildplan.BuildPlanService,
    mocker: pytest_mock.MockerFixture,
):
    """`build-on: all` is invalid, even when build-for is valid."""
    project_dict = default_project.model_dump()
    project_dict.update({"platforms": platforms})
    mocker.patch.object(project_service, "_load_raw_project", return_value=project_dict)
    with raises_craft_error(
        errors.CraftValidationError,
        match=re.escape(f"Bad bincraft.yaml content:\n{error}"),
    ):
        _ = build_plan_service.plan()


def test_build_for_all_with_other(
    default_project: models.SourceProject,
    project_service: services.ProjectService,
    build_plan_service: buildplan.BuildPlanService,
    mocker: pytest_mock.MockerFixture,
):
    """`build-for: all` is invalid, when there are other platforms."""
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
