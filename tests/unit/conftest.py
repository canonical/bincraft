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

from typing import cast

import craft_application.models
import pytest
from craft_platforms import DebianArchitecture
from sourcecraft.models import SourceProject
from sourcecraft.services import SourceInitService, SourcePackageService


@pytest.fixture
def extra_project_params():
    """Configuration fixture for the Project used by the default services."""
    return {}


@pytest.fixture
def default_project(extra_project_params):
    parts = extra_project_params.pop("parts", {})

    return SourceProject(
        name="fake-project",
        version="1.0",
        summary="fake project summary",
        description="fake project description",
        base="ubuntu@24.04",
        platforms={
            "amd64": craft_application.models.Platform(
                build_on=["amd64"], build_for=["amd64"]
            )
        },
        parts=parts,
        license="MIT",
        **extra_project_params,
    )


@pytest.fixture
def default_build_plan():
    from craft_application import models, util

    arch = DebianArchitecture.from_host()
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
def default_factory(default_project, default_build_plan):
    from craft_application.services import ServiceFactory
    from sourcecraft.application import APP_METADATA

    ServiceFactory.register("package", SourcePackageService)
    ServiceFactory.register("init", SourceInitService)
    factory = ServiceFactory(
        app=APP_METADATA,
        project=default_project,
    )
    factory.update_kwargs(
        "package",
        build_plan=default_build_plan,
    )

    return factory


@pytest.fixture
def package_service(default_factory) -> SourcePackageService:
    return cast(SourcePackageService, default_factory.package)


@pytest.fixture
def init_service(default_factory) -> SourceInitService:
    return cast(SourceInitService, default_factory.init)
