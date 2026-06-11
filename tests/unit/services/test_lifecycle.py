#  This file is part of bincraft.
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
"""Tests for bincraft's lifecycle service."""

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


@pytest.mark.usefixtures("default_project", "extra_project_params")
def test_build_environment(mocker, default_factory):
    mock_lifecycle = mocker.patch.object(
        LifecycleManager, "__init__", return_value=None
    )
    mock_result = mocker.Mock()
    mock_result.stdout = (
        "export CFLAGS='-O2 -g'\n"
        "export CXXFLAGS='-O2 -g'\n"
        "export LDFLAGS='-Wl,-Bsymbolic-functions'\n"
    )
    mocker.patch("bincraft.services.lifecycle.subprocess.run", return_value=mock_result)

    default_factory.get("project").configure(platform=None, build_for=None)
    default_factory.get("lifecycle")

    call = mock_lifecycle.mock_calls[0]
    assert list(call.kwargs["build_environment"]) == [
        "CFLAGS='-O2 -g'",
        "CXXFLAGS='-O2 -g'",
        "LDFLAGS='-Wl,-Bsymbolic-functions'",
    ]
