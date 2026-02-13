#  This file is part of sourcecraft.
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
"""Integration tests for the 'gradle' init profile."""

import shutil
from pathlib import Path

import craft_cli
import pytest
from craft_application.util import yaml
from sourcecraft.init_profiles import gradle

pytestmark = pytest.mark.slow


def test_gradle_error_caught(tmp_path):
    """Test error handling when Gradle fails with invalid syntax."""
    build_gradle = tmp_path / "build.gradle"
    build_gradle.write_text("invalid gradle syntax {{{")
    settings_gradle = tmp_path / "settings.gradle"
    settings_gradle.write_text("rootProject.name = 'test'")

    with pytest.raises(craft_cli.CraftError) as err:
        gradle.get_gradle_project_parts("my-project", tmp_path)

    details = err.value.details
    assert details is not None
    assert "Unexpected input: 'gradle syntax {{{'" in details


EXPECTED_PARTS = {
    "org-apache-commons-commons-text-1-11-0": {
        "source": "https://gitbox.apache.org/repos/asf/commons-text",
        "source-type": "git",
        "source-tag": "1.11.0",
        "plugin": "gradle",
        "gradle-task": "publish",
        "build-attributes": ["self-contained"],
        "after": ["org-apache-commons-commons-lang3-rel-commons-lang-3-13-0"],
    },
    "org-slf4j-slf4j-api-2-0-9": {
        "source": "https://github.com/qos-ch/slf4j.git",
        "source-type": "git",
        "source-tag": "2.0.9",
        "plugin": "gradle",
        "gradle-task": "publish",
        "build-attributes": ["self-contained"],
    },
    "org-apache-commons-commons-lang3-rel-commons-lang-3-13-0": {
        "source": "http://gitbox.apache.org/repos/asf/commons-lang.git",
        "source-type": "git",
        "source-tag": "rel/commons-lang-3.13.0",
        "plugin": "gradle",
        "gradle-task": "publish",
        "build-attributes": ["self-contained"],
    },
    "com-example-hello-test-1-0-0": {
        "source": ".",
        "plugin": "gradle",
        "build-packages": gradle.DEFAULT_BUILD_PACKAGES,
        "build-snaps": gradle.DEFAULT_BUILD_SNAPS,
        "build-attributes": ["self-contained"],
        "after": [
            "org-apache-commons-commons-text-1-11-0",
            "org-slf4j-slf4j-api-2-0-9",
        ],
    },
}


def test_gradle_parts(tmp_path):
    source_dir = Path(__file__).parent / "test_gradle" / "app"
    shutil.copytree(source_dir, tmp_path, dirs_exist_ok=True)

    parts_string = gradle.get_gradle_project_parts("my-project", tmp_path)
    parts = yaml.safe_yaml_load(parts_string)["parts"]

    # parts: main project + 3 dependencies
    # commons-text, slf4j-api as direct deps
    # commons-lang3 as transitive dep of commons-text

    for part_name in [
        "com-example-hello-test-1-0-0",
        "org-apache-commons-commons-text-1-11-0",
        "org-slf4j-slf4j-api-2-0-9",
        "org-apache-commons-commons-lang3-rel-commons-lang-3-13-0",
    ]:
        assert parts[part_name] == EXPECTED_PARTS[part_name]
