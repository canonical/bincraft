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
"""Integration tests for the application as a whole."""

import os
import shutil
import tarfile
from collections import Counter
from pathlib import Path
from typing import cast

import craft_application
import pytest
import yaml
from bincraft import application, models
from bincraft.services import BinPackageService, LinterService, SliceService
from craft_platforms import DebianArchitecture

from tests.integration.conftest import resolute_only, source_directories


@pytest.fixture(params=source_directories())
def directory(request: pytest.FixtureRequest) -> Path:
    return cast(Path, request.param)


@pytest.fixture
def inject_craft_sd(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("CRAFT_SD_ENV", "STAGING")
    monkeypatch.syspath_prepend("/snap/craft-sd/current/craft-plugins")


@pytest.fixture
def isolated_state_dir(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    # The new StateService keeps a 'state' directory that is based on the process' pid.
    # When running multiple tests on the same process we need to 'manually' point the
    # state directory to somewhere else so that tests don't conflict with each other.
    state_dir = tmp_path / "craft-state"
    state_dir.mkdir()
    monkeypatch.setenv("CRAFT_STATE_DIR", str(state_dir))


def check_metadata(
    check,
    *,
    metadata: models.SourceMetadata,
    project: models.SourceProject,
    arch: str,
) -> None:
    check.equal(metadata.name, project.name)
    check.equal(metadata.version, project.version)
    check.equal(metadata.architecture, arch)
    check.equal(metadata.description, project.description)
    check.equal(metadata.summary, project.summary)
    check.equal(metadata.title, project.title)
    check.equal(metadata.contact, project.contact)
    check.equal(metadata.license, project.license)


@pytest.mark.usefixtures("isolated_state_dir")
def test_bincraft_pack_clean(
    app_metadata, directory, monkeypatch, tmp_path, check, host_architecture: str
):
    project_dir = tmp_path / "project"
    monkeypatch.setenv("CRAFT_DEBUG", "1")
    monkeypatch.setattr("sys.argv", ["bincraft", "pack", "--destructive-mode"])
    shutil.copytree(directory, project_dir)
    monkeypatch.chdir(project_dir)
    craft_application.ServiceFactory.register("package", BinPackageService)
    craft_application.ServiceFactory.register("linter", LinterService)
    craft_application.ServiceFactory.register("slice", SliceService)
    services = craft_application.ServiceFactory(app=app_metadata)

    app = application.Bincraft(app_metadata, services)

    result = app.run()

    project = app.services.get("project").get()

    assert result == 0
    check.is_true((project_dir / "prime").exists())
    check.is_true((project_dir / "parts").exists())
    check.is_true((project_dir / "stage").exists())
    metadata_file = project_dir / "prime/metadata.yaml"
    check.is_true(metadata_file.exists())
    metadata = models.SourceMetadata.from_yaml_file(metadata_file)
    project = cast(models.SourceProject, app.services.get("project").get())
    check_metadata(
        check,
        metadata=metadata,
        project=project,
        arch=host_architecture,
    )
    check.equal(metadata.base, project.base)
    source_file = (
        project_dir / f"{metadata.name}_{metadata.version}_{host_architecture}.tar.xz"
    )
    check.is_true(source_file.exists())
    slice_file = project_dir / f"{metadata.name}-generated.yaml"
    check.is_true(slice_file.exists())
    with tarfile.open(source_file) as tar:
        raw_tar_metadata = tar.extractfile("./metadata.yaml")
        assert raw_tar_metadata is not None
        tar_metadata = models.SourceMetadata.unmarshal(yaml.safe_load(raw_tar_metadata))
    check.equal(tar_metadata, metadata)

    monkeypatch.setattr("sys.argv", ["bincraft", "clean", "--destructive-mode"])
    result = app.run()

    assert result == 0
    check.is_false((project_dir / "prime").exists())
    check.is_false((project_dir / "parts").exists())
    check.is_false((project_dir / "stage").exists())


@pytest.mark.usefixtures("isolated_state_dir")
def test_bincraft_metadata_is_packed_only_once(
    app_metadata, directory, monkeypatch, tmp_path, check
):
    arch = DebianArchitecture.from_host()
    project_dir = tmp_path / "project"
    monkeypatch.setenv("CRAFT_DEBUG", "1")
    monkeypatch.setattr("sys.argv", ["bincraft", "pack", "--destructive-mode"])
    shutil.copytree(directory, project_dir)
    monkeypatch.chdir(project_dir)

    craft_application.ServiceFactory.register("package", BinPackageService)
    craft_application.ServiceFactory.register("linter", LinterService)
    services = craft_application.ServiceFactory(app=app_metadata)

    app = application.Bincraft(app_metadata, services)

    result = app.run()

    assert result == 0
    with check:
        assert (project_dir / "prime").exists(), "Prime directory should be created"
    with check:
        assert (project_dir / "parts").exists(), "Parts directory should be created"
    with check:
        assert (project_dir / "stage").exists(), "Stage directory should be created"
    metadata_file = project_dir / "prime/metadata.yaml"
    with check:
        assert metadata_file.exists()
    metadata = models.SourceMetadata.from_yaml_file(metadata_file)
    bin_package_file = project_dir / f"{metadata.name}_{metadata.version}_{arch}.tar.xz"
    with check:
        assert bin_package_file.exists()
    with tarfile.open(bin_package_file) as tar:
        count_files = Counter(Path(file_in_archive.name) for file_in_archive in tar)
        assert count_files[Path("metadata.yaml")] == 1
        raw_tar_metadata = tar.extractfile("./metadata.yaml")
        assert raw_tar_metadata is not None
        tar_metadata = models.SourceMetadata.unmarshal(yaml.safe_load(raw_tar_metadata))
    check.equal(tar_metadata, metadata)

    monkeypatch.setattr("sys.argv", ["bincraft", "clean", "--destructive-mode"])
    result = app.run()

    assert result == os.EX_OK
    with check:
        assert not (project_dir / "prime").exists(), "Prime directory should be cleaned"
    with check:
        assert not (project_dir / "parts").exists(), "Parts directory should be cleaned"
    with check:
        assert not (project_dir / "stage").exists(), "Stage directory should be cleaned"


@resolute_only
def test_bincraft_init_and_pack(
    empty_project_dir: Path,
    bincraft_app: application.Bincraft,
    monkeypatch: pytest.MonkeyPatch,
    host_architecture: str,
    check,
):
    """Test if created file is ready to use."""
    monkeypatch.setenv("CRAFT_DEBUG", "1")

    monkeypatch.setattr("sys.argv", ["bincraft", "init"])
    init_result = bincraft_app.run()
    assert init_result == 0

    monkeypatch.setattr("sys.argv", ["bincraft", "pack", "--destructive-mode"])
    result = bincraft_app.run()

    assert result == 0
    check.is_true((empty_project_dir / "prime").exists())
    check.is_true((empty_project_dir / "parts").exists())
    check.is_true((empty_project_dir / "stage").exists())
    metadata_file = empty_project_dir / "prime/metadata.yaml"
    check.is_true(metadata_file.exists())
    metadata = models.SourceMetadata.from_yaml_file(metadata_file)
    project = cast(models.SourceProject, bincraft_app.services.get("project").get())
    check_metadata(
        check,
        metadata=metadata,
        project=project,
        arch=host_architecture,
    )
    source_file = (
        empty_project_dir
        / f"{metadata.name}_{metadata.version}_{host_architecture}.tar.xz"
    )
    check.is_true(source_file.exists())
    with tarfile.open(source_file) as tar:
        raw_tar_metadata = tar.extractfile("./metadata.yaml")
        assert raw_tar_metadata is not None
        tar_metadata = models.SourceMetadata.unmarshal(yaml.safe_load(raw_tar_metadata))
    check.equal(tar_metadata, metadata)

    monkeypatch.setattr("sys.argv", ["bincraft", "clean", "--destructive-mode"])
    result = bincraft_app.run()

    assert result == 0
    check.is_false((empty_project_dir / "prime").exists())
    check.is_false((empty_project_dir / "parts").exists())
    check.is_false((empty_project_dir / "stage").exists())


@pytest.mark.usefixtures("inject_craft_sd")
def test_bincraft_buildsets_help(
    empty_project_dir: Path,
    bincraft_app: application.Bincraft,
    monkeypatch: pytest.MonkeyPatch,
    check,
):
    """Test if created file is ready to use."""
    monkeypatch.setenv("CRAFT_DEBUG", "1")

    monkeypatch.setattr("sys.argv", ["bincraft", "help", "buildsets"])

    with pytest.raises(SystemExit) as exit_err:
        bincraft_app.run()

    assert exit_err.value.code == 0, "Application exit with success"
