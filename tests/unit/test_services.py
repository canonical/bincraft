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
"""Tests for sourcecraft services."""

from craft_platforms import DebianArchitecture
from sourcecraft import models


def test_generate_metadata(package_service, tmp_path):
    expected = models.SourceMetadata(
        name="fake-project",
        version="1.0",
        base="ubuntu@24.04",
        architecture=DebianArchitecture.from_host(),
    )

    assert package_service.metadata == expected


def test_pack(package_service, tmp_path):
    package_service.pack(prime_dir=tmp_path / "prime", dest=tmp_path)

    source_tarball = tmp_path / "fake-project_1.0_generic-x86-64.tar.xz"
    assert source_tarball.exists()
