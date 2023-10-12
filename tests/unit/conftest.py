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
from sourcecraft.services import SourcePackageService


@pytest.fixture(autouse=True)
def fake_host_architecture(mocker):
    """Set the host deb_arch to amd64."""
    mocker.patch(
        "sourcecraft.models.project.get_host_architecture", return_value="amd64"
    )


@pytest.fixture()
def fake_project_dir(basic_project, fs):
    root_dir = pathlib.Path("/root/project")
    fs.makedirs(root_dir)
    fs.makedir(root_dir / "prime")
    fs.makedirs(root_dir / "parts/fake-project/src")
    basic_project.to_yaml_file(pathlib.Path("/root/project/sourcecraft.yaml"))
    return root_dir


@pytest.fixture
def extra_project_params():
    """Configuration fixture for the Project used by the default services."""
    return {}


@pytest.fixture
def default_project(extra_project_params):
    from craft_application.models import ProjectName, SummaryStr, VersionStr
    from sourcecraft.models.project import Project
    from sourcecraft.models.util import SourceBase

    parts = extra_project_params.pop("parts", {})

    return Project(
        name=ProjectName("fake-project"),
        version=VersionStr("1.0"),
        summary=SummaryStr("fake project summary"),
        description="fake project description",
        base=SourceBase(name="ubuntu", channel="22.04"),
        parts=parts,
        license="MIT",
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


@pytest.fixture
def package_service(default_project, default_factory):
    from sourcecraft.application import APP_METADATA
    from sourcecraft.services import SourcePackageService

    return SourcePackageService(
        app=APP_METADATA,
        project=default_project,
        services=default_factory,
        platform="amd64",
        build_for="amd64",
    )
