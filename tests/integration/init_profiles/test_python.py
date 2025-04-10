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
"""Tests for the 'python' init profile."""

from textwrap import dedent

import pytest
from sourcecraft.init_profiles import python


@pytest.mark.slow
def test_get_report(tmp_path):
    pyproject = tmp_path / "pyproject.toml"
    pyproject.write_text(
        dedent("""\
        [project]
        name = "my-package"
        version = "1.0"
        description = "my-package"
        dependencies = [
          "craft-cli==3.0.0",
        ]
        requires-python = ">=3.10"

        [project.urls]
        Source = "www.example.com"
    """)
    )

    report = python.get_report(tmp_path)
    packages = [p["metadata"]["name"] for p in report["install"]]
    assert set(packages) == {
        "my-package",
        "craft-cli",
        "Jinja2",
        "overrides",
        "platformdirs",
        "typing_extensions",
        "MarkupSafe",
    }
