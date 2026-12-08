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
from bincraft import BasePackageService, models
from bincraft.services import BinPackageService
from craft_application import errors
from craft_application.services import base
from pytest_mock import MockerFixture


class FakeLifecycleService(base.AppService):
    def __init__(self, *args, prime_dir: Path, **kwargs) -> None:
        super().__init__(*args, **kwargs)
        self.requires_repack = False
        self.prime_dir = prime_dir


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
    ids=lambda p: f"{'_'.join(p)}-updated" if p else "default",
)
def extra_project_params(request: pytest.FixtureRequest) -> dict[str, str]:
    return cast(dict[str, str], request.param)


@pytest.fixture
def package_service_with_configured_project(
    project_service,
    package_service: BinPackageService,
    tmp_path: Path,
    mocker,
) -> BinPackageService:
    project_service.configure(platform=None, build_for=None)
    prime_dir = tmp_path / "prime"
    prime_dir.mkdir()
    package_service._services._services["lifecycle"] = FakeLifecycleService(
        package_service._app,
        package_service._services,
        prime_dir=prime_dir,
    )
    linter = package_service._services.get("linter")
    mocker.patch.object(linter, "post")
    return package_service


def test_pack(
    package_service_with_configured_project: BinPackageService,
    tmp_path,
    default_project: models.SourceProject,
    host_architecture: str,
):
    package_service_with_configured_project.set_output_dir(tmp_path)
    packed = package_service_with_configured_project.pack_artifacts()

    source_tarball = (
        tmp_path
        / f"{default_project.name}_{default_project.version}_{host_architecture}.tar.xz"
    )
    generated_package_slices_file = tmp_path / f"{default_project.name}-generated.yaml"
    assert packed == {None: True, "slice": True}
    assert source_tarball.exists()
    assert generated_package_slices_file.exists()


def test_bin_pack_runs_post_lint(
    package_service_with_configured_project: BinPackageService,
    tmp_path: Path,
):
    package_service_with_configured_project.set_output_dir(tmp_path)
    lifecycle = package_service_with_configured_project._services.get("lifecycle")
    linter = package_service_with_configured_project._services.get("linter")

    packed = package_service_with_configured_project.pack_artifacts()

    assert packed == {None: True, "slice": True}
    linter.post.assert_called_once_with([lifecycle.prime_dir])  # ty: ignore[missing-attribute]


def test_pack_skips_when_metadata_unchanged(
    package_service_with_configured_project: BinPackageService,
    tmp_path: Path,
):
    package_service_with_configured_project.set_output_dir(tmp_path)
    first_pack = package_service_with_configured_project.pack_artifacts()
    second_pack = package_service_with_configured_project.pack_artifacts()

    assert first_pack == {None: True, "slice": True}
    assert second_pack == {None: False, "slice": False}


def test_pack_does_not_keep_the_slices_of_an_earlier_pack(
    package_service_with_configured_project: BinPackageService,
    tmp_path: Path,
    default_project: models.SourceProject,
    mocker: MockerFixture,
):
    package_service = package_service_with_configured_project
    package_service.set_output_dir(tmp_path)
    lifecycle = cast(FakeLifecycleService, package_service._services.get("lifecycle"))
    slice_service = package_service._services.get("slice")
    generated_package_slices_file = tmp_path / f"{default_project.name}-generated.yaml"
    package_service.pack_artifacts()
    assert generated_package_slices_file.exists()

    # The parts change, and the slices of the new contents cannot be generated.
    lifecycle.requires_repack = True
    mocker.patch.object(
        slice_service,
        "generate_package_slices_file",
        side_effect=errors.CraftError("Cannot generate the slices."),
    )
    with pytest.raises(errors.CraftError, match="Cannot generate the slices"):
        package_service.pack_artifacts()

    # The file of the first pack describes other contents than the new archive.
    assert not generated_package_slices_file.exists()

    # Packing again fails again, instead of finding the bin already packed.
    lifecycle.requires_repack = False
    with pytest.raises(errors.CraftError, match="Cannot generate the slices"):
        package_service.pack_artifacts()


def test_metadata_file_in_package_file(
    package_service_with_configured_project: BinPackageService,
    tmp_path: Path,
):
    package_service_with_configured_project.set_output_dir(tmp_path)
    prime_dir = package_service_with_configured_project._services.get(
        "lifecycle"
    ).prime_dir

    assert not (prime_dir / "metadata.yaml").exists()

    package_service_with_configured_project.pack_artifacts()

    assert (prime_dir / "metadata.yaml").exists()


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
    # Don't call the real pack
    mocker.patch.object(BasePackageService, "_pack")

    package_service_with_configured_project._pack(path=tmp_path)

    mock_pre.assert_called_once_with([tmp_path / "prime"])
    mock_post.assert_called_once_with([tmp_path / "prime"])
