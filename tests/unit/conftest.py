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
"""Configuration for bincraft unit tests."""

import pathlib
from collections.abc import Generator
from typing import Any, cast

import pytest
from bincraft import cli
from bincraft.application import APP_METADATA
from bincraft.const import ProjectType
from bincraft.models import SourceProject
from bincraft.services import (
    BinPackageService,
    SourceInitService,
    SourceLifecycleService,
)
from craft_application import services
from craft_application.services.buildplan import BuildPlanService
from typing_extensions import override


@pytest.fixture
def extra_project_params():
    """Configuration fixture for the Project used by the default services."""
    return {}


@pytest.fixture
def default_project_raw(
    extra_project_params: dict[str, Any], host_architecture: str
) -> dict[str, Any]:
    # Need at least one part otherwise the packing is skipped altogether
    single_part = {
        "my-part": {
            "plugin": "nil",
        }
    }
    parts = extra_project_params.pop("parts", single_part)

    return {
        "name": "fake-project",
        "version": "1.0",
        "summary": "fake project summary",
        "description": "fake project description",
        "base": "ubuntu@24.04",
        "platforms": {host_architecture: None},
        "parts": parts,
        "license": "MIT",
    } | extra_project_params


@pytest.fixture
def default_project(default_project_raw: dict[str, Any]) -> SourceProject:
    return SourceProject.model_validate(default_project_raw)


@pytest.fixture
def fake_project_service_class(
    default_project_raw: dict[str, Any],
    default_project: SourceProject,
) -> type[services.ProjectService]:
    class FakeProjectService(services.ProjectService):
        @override
        def _load_raw_project(self) -> dict[str, Any]:  # type: ignore[reportIncompatibleMethodOverride]  # ty: ignore[override-of-final-method]
            return default_project_raw

        @override
        def resolve_project_file_path(self):
            return (self._project_dir / f"{self._app.name}.yaml").resolve()

        def set(self, value: SourceProject) -> None:
            """Set the project model. Only for use during testing!"""
            self._project_model = value
            self._platform = next(iter(value.platforms))
            self._build_for = value.platforms[self._platform].build_for[0]  # type: ignore[reportOptionalSubscript]

    return FakeProjectService


@pytest.fixture
def default_factory(
    default_project,
    fake_project_service_class,
    in_project_path: pathlib.Path,
) -> Generator[services.ServiceFactory, Any, Any]:
    cli._register_services(mode=ProjectType.BINCRAFT)
    services.ServiceFactory.register("project", fake_project_service_class)
    service_factory = services.ServiceFactory(app=APP_METADATA)
    service_factory.update_kwargs("project", project_dir=in_project_path)
    service_factory.update_kwargs(
        "lifecycle", work_dir=in_project_path, cache_dir=in_project_path / "cache"
    )

    yield service_factory
    # Restore default services, as cleanup for tests that come after this one
    services.ServiceFactory.reset()


@pytest.fixture
def package_service(default_factory) -> BinPackageService:
    return cast(BinPackageService, default_factory.package)


@pytest.fixture
def init_service(default_factory) -> SourceInitService:
    return cast(SourceInitService, default_factory.init)


@pytest.fixture
def build_plan_service(default_factory) -> BuildPlanService:
    return cast(BuildPlanService, default_factory.get("build_plan"))


@pytest.fixture
def project_service(default_factory) -> services.ProjectService:
    return cast(services.ProjectService, default_factory.get("project"))


@pytest.fixture
def lifecycle_service(default_factory) -> SourceLifecycleService:
    return cast(SourceLifecycleService, default_factory.lifecycle)
