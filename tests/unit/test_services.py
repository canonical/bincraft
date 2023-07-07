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
"""Tests for sourcecraft services."""
import datetime
import platform

import pytest
from sourcecraft import models, services

pyfakefs_xfail = pytest.mark.xfail(
    platform.python_version().startswith("3.12")
    # Expire this shortly after the release of 3.12.1
    # https://peps.python.org/pep-0693/
    and datetime.date.today() < datetime.date(2023, 12, 10),
    reason="pyfakefs is having problems with Python 3.12. "
    "https://github.com/pytest-dev/pyfakefs/issues/836",
    strict=False,
)


def test_generate_metadata(app_metadata, basic_project, tmp_path):
    service = services.SourcePackageService(
        app_metadata, basic_project, work_dir=tmp_path, prime_dir=tmp_path / "prime"
    )

    expected = models.SourceMetadata(
        name="fake-project",
        version="0.0",
        base=models.util.SourceBase(name="ubuntu", channel="22.04"),
    )

    assert service.metadata == expected


@pyfakefs_xfail
def test_pack_tarball_file(basic_project, fake_project_dir, app_metadata):
    prime_dir = fake_project_dir / "prime"
    service = services.SourcePackageService(
        app_metadata, basic_project, work_dir=fake_project_dir, prime_dir=prime_dir
    )
    source_tarball = fake_project_dir / "fake-project_0.0.tar.xz"

    service.pack(fake_project_dir)
    assert source_tarball.exists()


@pyfakefs_xfail
def test_pack_tarball_yaml(basic_project, fake_project_dir, app_metadata):
    prime_dir = fake_project_dir / "prime"
    service = services.SourcePackageService(
        app_metadata, basic_project, work_dir=fake_project_dir, prime_dir=prime_dir
    )
    source_tarball = fake_project_dir / "fake-project_0.0.tar.xz"

    service.pack(fake_project_dir)

    assert source_tarball.exists()
