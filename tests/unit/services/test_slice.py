#  This file is part of bincraft.
#
#  Copyright 2026 Canonical Ltd.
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

from pathlib import Path
from typing import Any

import pytest
import yaml
from bincraft.services.slice import SliceService
from pytest_mock import MockerFixture


@pytest.mark.usefixtures("default_project")
@pytest.mark.parametrize(
    ("parts", "primed_files_map", "expected_dict"),
    [
        pytest.param(
            {"nil-part": {"plugin": "nil"}},
            {"nil-part": {Path("usr/bin/tool")}},
            {
                "package": "fake-project",
                "slices": {},
            },
            id="non-bincraft-plugin-ignored",
        ),
        pytest.param(
            {"go-part": {"plugin": "go", "source": "."}},
            {"go-part": set()},
            {
                "package": "fake-project",
                "slices": {},
            },
            id="ignore-bincraft-plugin-with-no-primed-files",
        ),
        pytest.param(
            {"go-part": {"plugin": "go", "source": "."}},
            {"go-part": {Path("usr/bin/tool")}},
            {
                "package": "fake-project",
                "slices": {
                    "bins": {
                        "contents": {
                            "/usr/bin/tool": None,
                        }
                    },
                },
            },
            id="single-part",
        ),
        pytest.param(
            {
                "part-a": {"plugin": "go", "source": "."},
                "part-b": {"plugin": "go", "source": "."},
            },
            {
                "part-a": {Path("usr/bin/tool-a")},
                "part-b": {Path("usr/bin/tool-b")},
            },
            {
                "package": "fake-project",
                "slices": {
                    "bins-part-a": {
                        "contents": {
                            "/usr/bin/tool-a": None,
                        }
                    },
                    "bins-part-b": {
                        "contents": {
                            "/usr/bin/tool-b": None,
                        }
                    },
                },
            },
            id="multi-part",
        ),
    ],
)
def test_generate_psd(
    mocker: MockerFixture,
    default_factory,
    tmp_path: Path,
    parts: dict[str, Any],
    primed_files_map: dict[str, set[Path]],
    expected_dict: dict[str, Any],
) -> None:
    project_service = default_factory.get("project")
    project_service.configure(platform=None, build_for=None)
    project_service.get().parts = parts

    mock_lifecycle = mocker.Mock()
    mock_lifecycle.get_primed_files.side_effect = lambda part: primed_files_map.get(
        part, set()
    )
    default_factory._services["lifecycle"] = mock_lifecycle

    slice_service: SliceService = default_factory.get("slice")
    output_path = tmp_path / "test-pkg-generated.yaml"

    slice_service.generate_psd(output_path)

    assert output_path.is_file()
    assert yaml.safe_load(output_path.read_text()) == expected_dict


@pytest.mark.usefixtures("default_project")
def test_generate_psd_gives_the_build_dir_to_the_plugins(
    mocker: MockerFixture, default_factory, tmp_path: Path
) -> None:
    project_service = default_factory.get("project")
    project_service.configure(platform=None, build_for=None)
    project_service.get().parts = {"go-part": {"plugin": "go", "source": "."}}

    mock_lifecycle = mocker.Mock()
    mock_lifecycle.get_primed_files.return_value = {Path("usr/bin/tool")}
    mock_lifecycle.get_part_build_dir.return_value = tmp_path / "build"
    default_factory._services["lifecycle"] = mock_lifecycle
    get_slices = mocker.patch(
        "bincraft.plugins.go.go_plugin.GoPlugin.get_slices_from_build",
        return_value={},
    )

    default_factory.get("slice").generate_psd(tmp_path / "out.yaml")

    mock_lifecycle.get_part_build_dir.assert_called_once_with("go-part")
    get_slices.assert_called_once_with(
        {Path("usr/bin/tool")},
        "go-part",
        is_multi_part=False,
        build_dir=tmp_path / "build",
    )
