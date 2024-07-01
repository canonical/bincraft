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
"""Configuration for sourcecraft unit tests."""

import craft_application.models
import pytest
from sourcecraft.models import SourceProject
from sourcecraft.services import SourcePackageService


@pytest.fixture(autouse=True)
def fake_host_architecture(mocker):
    """Set the host deb_arch to amd64."""
    mocker.patch("platform.machine", return_value="x86_64")


@pytest.fixture
def extra_project_params():
    """Configuration fixture for the Project used by the default services."""
    return {}


@pytest.fixture
def default_project(extra_project_params):
    from craft_application.models import ProjectName, SummaryStr, VersionStr
    from sourcecraft.models.util import LicenseStr

    parts = extra_project_params.pop("parts", {})

    return SourceProject(
        name=ProjectName("fake-project"),
        version=VersionStr("1.0"),
        summary=SummaryStr("fake project summary"),
        description="fake project description",
        base="ubuntu@24.04",
        platforms={
            "amd64": craft_application.models.Platform(
                build_on=["amd64"], build_for=["amd64"]
            )
        },
        parts=parts,
        license=LicenseStr("MIT"),
        **extra_project_params,
    )


@pytest.fixture
def default_factory(default_project):
    from craft_application.services import ServiceFactory
    from sourcecraft.application import APP_METADATA

    factory = ServiceFactory(
        app=APP_METADATA,
        project=default_project,
        PackageClass=SourcePackageService,
    )
    factory.set_kwargs(
        "package",
        build_for="amd64",
    )

    return factory


@pytest.fixture()
def default_build_plan():
    from craft_application import models, util

    # Set the build info base to match the host's, so we can test in destructive
    # mode with no issues.
    # TODO: use craft-platforms to get host architecture (#82)
    arch = util.get_host_architecture()
    base = util.get_host_base()

    return [
        models.BuildInfo(
            platform="generic-x86-64",
            build_on=arch,
            build_for=arch,
            base=base,
        )
    ]


@pytest.fixture
def package_service(default_project, default_factory, default_build_plan):
    from sourcecraft.application import APP_METADATA
    from sourcecraft.services import SourcePackageService

    return SourcePackageService(
        app=APP_METADATA,
        project=default_project,
        services=default_factory,
        build_plan=default_build_plan,
    )
