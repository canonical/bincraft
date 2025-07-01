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
"""Tests for the 'maven' init profile."""

import shutil
from pathlib import Path
from textwrap import dedent

import craft_cli
import pytest
from craft_application.util import yaml
from sourcecraft.init_profiles import maven

pytestmark = pytest.mark.slow


def test_maven_error_caught(tmp_path):
    pom = tmp_path / "pom.xml"
    pom.write_text(
        dedent("""
        <?xml version="1.0" encoding="UTF-8"?>
        <project xmlns="http://maven.apache.org/POM/4.0.0" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
                 xsi:schemaLocation="http://maven.apache.org/POM/4.0.0 https://maven.apache.org/xsd/maven-4.0.0.xsd">
            <modelVersion>4.0.0</modelVersion>

            <groupId>org.starcraft</groupId>
            <artifactId>java-craft-hello</artifactId>
            <packaging>jar</packaging>
            <version>0.1.0</version>

            <bad-element>banana</bad-element>
        </project>
    """)
    )

    with pytest.raises(craft_cli.CraftError) as err:
        maven.get_maven_project_parts("my-project", tmp_path)

    details = err.value.details
    assert details is not None
    assert "Unrecognised tag: 'bad-element'" in details


def test_maven_parts(tmp_path):
    source_dir = Path(__file__).parent / "test_maven"
    shutil.copytree(source_dir, tmp_path, dirs_exist_ok=True)

    parts_string = maven.get_maven_project_parts("my-project", tmp_path)
    parts = yaml.safe_yaml_load(parts_string)["parts"]
    assert len(parts) == 2

    dependency = parts["java-hello-maven-central"]
    assert dependency == {
        "source": "https://github.com/backpaper0/hello-maven-central",
        "source-type": "git",
        "source-tag": "1.2.0",
        "plugin": "maven-use",
        "build-attributes": ["self-contained"],
    }

    main_part = parts["java-java-craft-hello"]
    assert main_part == {
        "source": ".",
        "plugin": "maven",
        "after": ["java-hello-maven-central"],
        "build-packages": maven.DEFAULT_BUILD_PACKAGES,
        "build-attributes": ["self-contained"],
    }
