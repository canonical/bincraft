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
"""Tests for bincraft's package service."""

from pathlib import Path
from typing import cast

import pytest
from bincraft import models
from bincraft.services import BinPackageService
from pytest_mock import MockerFixture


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
def extra_project_params(request: pytest.FixtureRequest) -> dict[str, str]:
    return cast(dict[str, str], request.param)


@pytest.fixture
def package_service_with_configured_project(
    project_service,
    package_service: BinPackageService,
) -> BinPackageService:
    project_service.configure(platform=None, build_for=None)
    return package_service


def test_pack(
    package_service_with_configured_project: BinPackageService,
    tmp_path,
    default_project: models.SourceProject,
    host_architecture: str,
):
    package_service_with_configured_project.pack(
        prime_dir=tmp_path / "prime", dest=tmp_path
    )

    source_tarball = (
        tmp_path
        / f"{default_project.name}_{default_project.version}_{host_architecture}.tar.xz"
    )
    assert source_tarball.exists()


def test_generate_metadata(
    package_service_with_configured_project: BinPackageService,
    host_architecture: str,
    extra_project_params: dict[str, str],
):
    expected = models.SourceMetadata(
        name="fake-project",
        version="1.0",
        base="ubuntu@24.04",
        architecture=host_architecture,
        summary="fake project summary",
        description="fake project description",
        title=None,
        license="MIT",
        contact=None,
    )

    assert package_service_with_configured_project.metadata == expected.model_copy(
        update=extra_project_params
    )


def test_pack_runs_pre_and_post_linters(
    package_service_with_configured_project: BinPackageService,
    tmp_path: Path,
    mocker: MockerFixture,
) -> None:
    linter_svc = package_service_with_configured_project._services.get("linter")
    mock_pre = mocker.patch.object(linter_svc, "pre")
    mock_post = mocker.patch.object(linter_svc, "post")

    package_service_with_configured_project.pack(
        prime_dir=tmp_path / "prime", dest=tmp_path
    )

    mock_pre.assert_called_once_with([tmp_path / "prime"])
    mock_post.assert_called_once_with([tmp_path / "prime"])
