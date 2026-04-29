#  This file is part of sourcecraft.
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
"""Source project model tests."""

from typing import cast

import pytest
from pydantic_core import ValidationError
from sourcecraft import const
from sourcecraft.models.project import SourceProject


@pytest.fixture(
    params=[
        "GPL-2.0",
        "MIT",
        "proprietary",
        None,
    ],
)
def valid_sourcecraft_license(request: pytest.FixtureRequest) -> str | None:
    return cast(str | None, request.param)


@pytest.mark.parametrize(
    ("base", "build_base"),
    [
        ("ubuntu@22.04", None),
        ("ubuntu@22.04", "ubuntu@22.04"),
        ("ubuntu@24.04", None),
        ("ubuntu@24.04", "ubuntu@24.04"),
        ("ubuntu@26.04", "devel"),
    ],
)
def test_effective_base(base, build_base, valid_sourcecraft_license):
    project = SourceProject.unmarshal(
        {
            "name": "fake-project",
            "version": "0.0",
            "summary": "fake summary",
            "description": "fake description",
            "license": valid_sourcecraft_license,
            "platforms": {"arm64": None},
            "parts": {"fake-project": {"plugin": "nil"}},
            "base": base,
            "build-base": build_base,
        }
    )

    if build_base == "devel":
        assert project.effective_base == "devel"
    else:
        assert project.effective_base == base


@pytest.mark.xfail(reason="No devel base to test against currently", strict=True)
@pytest.mark.parametrize("build_base", [const.CURRENT_DEVEL_BASE, None])
def test_devel_base_validation(build_base):
    devel_base = const.CURRENT_DEVEL_BASE
    data = {
        "name": "fake-project",
        "version": "0.0",
        "summary": "fake summary",
        "description": "fake description",
        "platforms": {"arm64": None},
        "parts": {"fake-project": {"plugin": "nil"}},
        "base": devel_base,
        "build-base": build_base,
    }

    expected = f"A development build-base must be used when base is '{devel_base}'"
    with pytest.raises(ValidationError, match=expected):
        _ = SourceProject.unmarshal(data)


@pytest.mark.parametrize(
    ("contact", "expected_contact"),
    [
        pytest.param(
            "https://contact.url.localhost",
            ["https://contact.url.localhost"],
            id="single-url",
        ),
        pytest.param("fake-mail@localhost", ["fake-mail@localhost"], id="single-email"),
        pytest.param(
            ["fake-mail@localhost", "another-fake-mail@localhost"],
            ["fake-mail@localhost", "another-fake-mail@localhost"],
            id="multiple-emails",
        ),
        pytest.param(
            ["https://contact.url.localhost", "https://another.url.localhost"],
            ["https://contact.url.localhost", "https://another.url.localhost"],
            id="multiple-urls",
        ),
        pytest.param(
            ["https://contact.url.localhost", "another-fake-mail@localhost"],
            ["https://contact.url.localhost", "another-fake-mail@localhost"],
            id="mixed",
        ),
        pytest.param(None, None, id="no-contact"),
    ],
)
def test_contact(
    contact: str | list[str] | None,
    expected_contact: list[str] | None,
):
    project = SourceProject.unmarshal(
        {
            "name": "fake-project",
            "version": "0.0",
            "summary": "fake summary",
            "description": "fake description",
            "license": None,
            "platforms": {"arm64": None},
            "parts": {"fake-project": {"plugin": "nil"}},
            "contact": contact,
            "base": "ubuntu@24.04",
        }
    )

    assert project.contact == expected_contact
