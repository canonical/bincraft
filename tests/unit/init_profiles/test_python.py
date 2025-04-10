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

import json
from pathlib import Path
from typing import Any

import pytest
from sourcecraft.init_profiles import python


def _get_report() -> dict[str, Any]:
    report_path = Path(__file__).parent / "data/craft-cli.json"
    with report_path.open("r") as f:
        return json.load(f)


def _create_packages() -> python.Packages:
    return python.Packages(
        packages={
            "A": python.PythonPackage(url="www.example.com", version="vA", deps=set()),
            "B": python.PythonPackage(url="www.example.com", version="vB", deps=set()),
            "C": python.PythonPackage(
                url="www.example.com", version="vC", deps=set("A")
            ),
            "D": python.PythonPackage(
                url="www.example.com", version="vD", deps={"B", "C"}
            ),
            "E": python.PythonPackage(
                url="www.example.com", version="vE", deps=set("D")
            ),
        },
        package_order=["A", "B", "C", "D", "E"],
    )


def test_get_packages():
    report = _get_report()
    packages = python.get_packages(report)

    assert len(packages.packages) == 6
    assert packages.package_order == [
        "markupsafe",
        "overrides",
        "platformdirs",
        "typing-extensions",
        "jinja2",
        "craft-cli",
    ]


def test_get_packages_empty_report():
    report = {}

    with pytest.raises(ValueError, match="Pip report contains no installed packages"):
        _ = python.get_packages(report)


def test_get_packages_circular_deps():
    report = {
        "install": [
            {"metadata": {"name": "aa", "version": "1", "requires_dist": ["bb"]}},
            {"metadata": {"name": "bb", "version": "1", "requires_dist": ["aa"]}},
        ]
    }

    packages = python.get_packages(report)

    assert len(packages.packages) == 2

    # Sorted alphabetically
    assert packages.package_order == ["aa", "bb"]

    # The packages dependencies are still declared
    assert packages.packages["aa"].deps == {"bb"}
    assert packages.packages["bb"].deps == {"aa"}


def test_get_parts():
    packages = _create_packages()
    build_parts = python.get_build_time_parts()

    parts = python.get_parts(packages)

    assert len(parts) == len(build_parts) + len(packages.packages)

    for build_part in build_parts:
        assert parts[build_part] == build_parts[build_part]

    # The parts with no dependencies come after the "build-deps" part
    assert parts["A"]["after"] == ["build-deps"]
    assert parts["B"]["after"] == ["build-deps"]

    # The 'main' part has local source
    assert parts["E"]["source"] == "."
    assert "source-type" not in parts["E"]
    assert "source-tag" not in parts["E"]

    assert parts["D"]["after"] == ["B", "C"]

    # 'main' part comes after 'D'
    assert parts["E"]["after"] == ["D"]

    # 'main' part stages everything
    assert "stage" not in parts["E"]


@pytest.mark.parametrize(
    ("deps", "expected_after"),
    [(set(), ["build-deps"]), ({"dep1", "dep2"}, ["dep1", "dep2"])],
)
def test_build_part(deps, expected_after):
    package = python.PythonPackage(version="1.2.3", url="www.example.com", deps=deps)
    part = python.build_part(package)

    expected_part = {
        "plugin": "python",
        "python-packages": [],
        "source": "www.example.com",
        "source-type": "git",
        "source-tag": "1.2.3",
        "build-environment": [
            {"PIP_NO_INDEX": "1"},
            {"PIP_NO_BUILD_ISOLATION": "0"},
            {"PYTHONPATH": "${CRAFT_STAGE}/lib/python3.12/site-packages/"},
        ],
        "after": expected_after,
        "stage": [
            "-bin/activate*",
            "-bin/pip",
            "-bin/pip3*",
            "-bin/python*",
            "-lib/python3.12/site-packages/pip/",
            "-lib/python3.12/site-packages/pip-*dist-info/",
            "-pyvenv.cfg",
        ],
    }

    assert part == expected_part


@pytest.mark.parametrize(
    "metadata",
    [
        {"project_url": ["Source, www.example.com"]},
        {"project_url": ["Source Code, www.example.com"]},
        {"project_url": ["Code, www.example.com"]},
        {"project_url": ["Repository, www.example.com"]},
        {"home_page": "www.example.com"},
    ],
)
def test_get_source(metadata):
    assert python.get_source(metadata) == "www.example.com"


def test_get_source_no_url():
    assert python.get_source({}) == "fixme-unable-to-parse-source"


@pytest.mark.parametrize(
    "package_name", ["craft-cli", "craft.cli", "Craft-Cli", "craft_cli"]
)
def test_normalize_name(package_name):
    assert python.normalize(package_name) == "craft-cli"


def test_get_dependencies():
    requires_dist = [
        "platformdirs",
        "jinja2 >=3.1.5",
        "MarkupSafe>=2.0",
        'pywin32 ; sys_platform == "win32"',
        "pytest ==8.3.3 ; extra == 'dev'",
    ]

    metadata = {"requires_dist": requires_dist}
    assert python.get_dependencies(metadata) == {"platformdirs", "jinja2", "markupsafe"}
