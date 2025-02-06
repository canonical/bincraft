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
"""Tests for sourcecraft's package service."""

from typing import cast

import pytest
from craft_platforms import DebianArchitecture
from sourcecraft import SourcePackageService, models


def test_pack(package_service, tmp_path):
    package_service.pack(prime_dir=tmp_path / "prime", dest=tmp_path)

    source_tarball = tmp_path / "fake-project_1.0_generic-x86-64.tar.xz"
    assert source_tarball.exists()


@pytest.fixture(
    params=[
        {},
        {"title": "new fake project title"},
        {"license": "proprietary"},
        {"summary": "another-summary"},
        {"contact": ["https://some.url.localhost"]},
        {
            "title": "new fake project title",
            "license": "GPL-2.0",
            "summary": "another-summary",
            "contact": ["https://some.url.localhost"],
        },
    ],
    ids=lambda p: f"{'_'.join(p)}-updated" or "default",
)
def extra_project_fields(request: pytest.FixtureRequest) -> dict[str, str]:
    return cast(dict[str, str], request.param)


@pytest.fixture
def package_service_with_custom_project(
    extra_project_fields: dict[str, str | list[str] | None],
    default_project,
    default_build_plan,
) -> SourcePackageService:
    from craft_application.services import ServiceFactory
    from sourcecraft.application import APP_METADATA

    ServiceFactory.register("package", SourcePackageService)
    factory = ServiceFactory(
        app=APP_METADATA,
        project=default_project.model_copy(update=extra_project_fields),
    )
    factory.update_kwargs(
        "package",
        build_plan=default_build_plan,
    )

    return cast(SourcePackageService, factory.package)


def test_generate_metadata(
    package_service_with_custom_project: SourcePackageService,
    tmp_path,
    extra_project_fields: dict[str, str | list[str] | None],
):
    expected = models.SourceMetadata(
        name="fake-project",
        version="1.0",
        base="ubuntu@24.04",
        architecture=DebianArchitecture.from_host(),
        summary="fake project summary",
        description="fake project description",
        title=None,
        license="MIT",
        contact=None,
    )

    assert package_service_with_custom_project.metadata == expected.model_copy(
        update=extra_project_fields
    )
