#  This file is part of bincraft.
#
#  Copyright 2024 Canonical Ltd.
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
"""Integration tests for the init command."""

from pathlib import Path

import pytest
from bincraft import application


def test_bincraft_yaml_creation(
    empty_project_dir: Path,
    bincraft_app: application.Bincraft,
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    monkeypatch.setenv("CRAFT_DEBUG", "1")
    monkeypatch.setattr("sys.argv", ["bincraft", "init"])

    result = bincraft_app.run()

    assert result == 0

    assert (empty_project_dir / "bincraft.yaml").exists(), (
        "Bincraft yaml should be created"
    )
