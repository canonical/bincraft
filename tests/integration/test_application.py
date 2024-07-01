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
"""Integration tests for the application as a whole."""
import shutil
import tarfile

import craft_application
import pytest
import yaml
from sourcecraft import SourcePackageService, application, models

from tests.integration.conftest import source_directories

pytestmark = pytest.mark.parametrize("directory", source_directories())


def test_sourcecraft_pack_clean(app_metadata, directory, monkeypatch, tmp_path, check):
    # TODO: use craft-platforms to get host architecture (#82)
    arch = craft_application.util.get_host_architecture()  # type: ignore[reportAttributeAccessIssue]
    project_dir = tmp_path / "project"
    monkeypatch.setenv("CRAFT_DEBUG", "1")
    monkeypatch.setattr("sys.argv", ["sourcecraft", "pack", "--destructive-mode"])
    shutil.copytree(directory, project_dir)
    monkeypatch.chdir(project_dir)
    services = craft_application.ServiceFactory(
        app=app_metadata,
        PackageClass=SourcePackageService,
    )

    app = application.Sourcecraft(app_metadata, services)

    result = app.run()

    assert result == 0
    check.is_true((project_dir / "prime").exists())
    check.is_true((project_dir / "parts").exists())
    check.is_true((project_dir / "stage").exists())
    metadata_file = project_dir / "prime/metadata.yaml"
    check.is_true(metadata_file.exists())
    metadata = models.SourceMetadata.from_yaml_file(metadata_file)
    check.equal(metadata.name, app.project.name)
    check.equal(metadata.version, app.project.version)
    source_file = project_dir / f"{metadata.name}_{metadata.version}_{arch}.tar.xz"
    check.is_true(source_file.exists())
    with tarfile.open(source_file) as tar:
        raw_tar_metadata = tar.extractfile("metadata.yaml")
        assert raw_tar_metadata is not None
        tar_metadata = models.SourceMetadata.unmarshal(yaml.safe_load(raw_tar_metadata))
    check.equal(tar_metadata, metadata)

    monkeypatch.setattr("sys.argv", ["sourcecraft", "clean", "--destructive-mode"])
    result = app.run()

    assert result == 0
    check.is_false((project_dir / "prime").exists())
    check.is_false((project_dir / "parts").exists())
    check.is_false((project_dir / "stage").exists())
