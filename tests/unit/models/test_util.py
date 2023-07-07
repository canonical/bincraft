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
"""Tests for utility models."""
import pytest
from craft_application.errors import CraftValidationError
from pydantic import ValidationError
from sourcecraft.models.util import LicenseStr, SourceBase


@pytest.mark.parametrize(
    "base_dict",
    [
        {"name": "ubuntu", "channel": "22.04"},
        {"name": "ubuntu", "channel": "23.04"},
        {"name": "ubuntu", "channel": "devel"},
    ],
)
def test_source_base_valid(base_dict):
    base = SourceBase.unmarshal(base_dict)

    assert base.marshal() == base_dict


@pytest.mark.parametrize(
    "base_dict",
    [
        pytest.param({}, id="empty"),
        pytest.param({"name": "windows", "channel": "11"}, id="invalid-name"),
        pytest.param({"name": "ubuntu", "channel": "4.04"}, id="invalid-channel"),
    ],
)
def test_source_base_invalid_dict(base_dict):
    with pytest.raises(ValidationError):
        SourceBase.unmarshal(base_dict)


@pytest.mark.parametrize(
    ("license_str", "license_value"),
    [
        ("MIT", "MIT"),
        ("GPL-3.0", "GPL-3.0-only"),
        ("GPL-3.0+", "GPL-3.0-or-later"),
    ],
)
def test_license_str_valid(license_str, license_value):
    assert LicenseStr.validate(license_str) == license_value


@pytest.mark.parametrize("license_str", [None, "Copyright 1990", "Proprietary"])
def test_license_str_invalid(license_str):
    with pytest.raises(CraftValidationError):
        LicenseStr.validate(license_str)
