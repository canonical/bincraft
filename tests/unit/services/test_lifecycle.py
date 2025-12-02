#  This file is part of sourcecraft.
#
#  Copyright 2025 Canonical Ltd.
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
"""Tests for sourcecraft's lifecycle service."""

import pytest
from craft_parts import LifecycleManager


@pytest.mark.usefixtures("default_project", "extra_project_params")
@pytest.mark.parametrize(
    ("extra_project_params", "expected_default"),
    [
        # Jammy cases (no usrmerge)
        pytest.param({"base": "ubuntu@22.04"}, False, id="jammy"),
        # Noble cases (no usrmerge)
        pytest.param({"base": "ubuntu@24.04"}, False, id="noble"),
        # Resolute cases (currently devel) (yes usrmerge)
        pytest.param({"base": "ubuntu@26.04", "build-base": "devel"}, True, id="devel"),
    ],
)
def test_usrmerged_by_default(
    mocker,
    default_factory,
    expected_default,
):
    mock_lifecycle = mocker.patch.object(
        LifecycleManager, "__init__", return_value=None
    )
    default_factory.get("project").configure(platform=None, build_for=None)

    # Initialize the lifecycle service
    default_factory.get("lifecycle")

    assert mock_lifecycle.called

    call = mock_lifecycle.mock_calls[0]

    assert call.kwargs["usrmerged_by_default"] == expected_default
