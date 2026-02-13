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
"""Tests for the 'gradle' init profile."""

import shutil
from pathlib import Path

import pytest
from sourcecraft.init_profiles import gradle


@pytest.fixture
def gradle_repo(tmp_path):
    source_dir = Path(__file__).parent / "test_gradle"
    gradle_poms = tmp_path / ".gradle/caches/modules-2/files-2.1"

    poms = [
        ("org.apache.commons", "commons-text", "1.11.0", "commons-text-1.11.0.pom"),
        ("org.apache.commons", "commons-lang3", "3.13.0", "commons-lang3-3.13.0.pom"),
        ("org.slf4j", "slf4j-api", "2.0.9", "slf4j-api-2.0.9.pom"),
        ("org.slf4j", "slf4j-parent", "2.0.9", "slf4j-parent-2.0.9.pom"),
        ("org.slf4j", "slf4j-bom", "2.0.9", "slf4j-bom-2.0.9.pom"),
    ]

    for group_id, artifact_id, version, pom_filename in poms:
        pom_dir = gradle_poms / group_id / artifact_id / version / "randomhash123"
        pom_dir.mkdir(parents=True)
        shutil.copy(source_dir / pom_filename, pom_dir / pom_filename)

    return tmp_path


@pytest.fixture
def gradle_poms(gradle_repo):
    return gradle_repo / ".gradle/caches/modules-2/files-2.1"


def test_get_url_and_tag_no_tag(gradle_poms):
    commons_text_pom = (
        gradle_poms
        / "org.apache.commons/commons-text/1.11.0/randomhash123/commons-text-1.11.0.pom"
    )

    url, tag = gradle._get_url_and_tag(commons_text_pom, gradle_poms)

    assert url == "https://gitbox.apache.org/repos/asf/commons-text"
    assert tag is None


def test_get_url_and_tag_with_tag(gradle_poms):
    commons_lang_pom = (
        gradle_poms
        / "org.apache.commons/commons-lang3/3.13.0/randomhash123/commons-lang3-3.13.0.pom"
    )

    url, tag = gradle._get_url_and_tag(commons_lang_pom, gradle_poms)

    assert url == "http://gitbox.apache.org/repos/asf/commons-lang.git"
    assert tag == "rel/commons-lang-3.13.0"


def test_get_url_and_tag_no_scm_no_parent(tmp_path):
    pom = tmp_path / "pom.xml"
    pom.write_text("""<project></project>""")

    url, tag = gradle._get_url_and_tag(pom, tmp_path)
    assert url == "unknown-source-url"
    assert tag is None


def test_get_url_and_tag_no_scm_with_parent(gradle_poms):
    # slf4j-api has SCM in a pom file referenced in parent element
    slf4j_api_pom = (
        gradle_poms / "org.slf4j/slf4j-api/2.0.9/randomhash123/slf4j-api-2.0.9.pom"
    )

    url, tag = gradle._get_url_and_tag(slf4j_api_pom, gradle_poms)

    assert url == "https://github.com/qos-ch/slf4j.git"
    assert tag is None


def test_parse_nodes_missing_pom(gradle_repo):
    """Test that artifacts without POMs get unknown-source-url."""
    nodes = [
        "2 com.missing:no-pom:1.0.0",
    ]

    artifacts = gradle._parse_nodes(nodes, gradle_repo)

    assert artifacts[2].url == "unknown-source-url"


# Expected artifacts from the set of nodes listed in "test_gradle/gradle-deps.tgf".
# The numbers are identifiers for each node in the dependency graph.
EXPECTED_NODE_ARTIFACTS = {
    1: gradle.GradleArtifact(
        group_id="com.example",
        artifact_id="hello-test",
        version="1.0.0",
        url=".",
        main_project=True,
    ),
    2: gradle.GradleArtifact(
        group_id="org.apache.commons",
        artifact_id="commons-text",
        version="1.11.0",
        url="https://gitbox.apache.org/repos/asf/commons-text",
        main_project=False,
    ),
    3: gradle.GradleArtifact(
        group_id="org.slf4j",
        artifact_id="slf4j-api",
        version="2.0.9",
        url="https://github.com/qos-ch/slf4j.git",
        main_project=False,
    ),
    4: gradle.GradleArtifact(
        group_id="org.apache.commons",
        artifact_id="commons-lang3",
        version="rel/commons-lang-3.13.0",
        url="http://gitbox.apache.org/repos/asf/commons-lang.git",
        main_project=False,
    ),
}

EXPECTED_PARTS = {
    "com-example-hello-test-1-0-0": {
        "after": [
            "org-apache-commons-commons-text-1-11-0",
            "org-slf4j-slf4j-api-2-0-9",
        ],
        "build-packages": gradle.DEFAULT_BUILD_PACKAGES,
        "build-snaps": gradle.DEFAULT_BUILD_SNAPS,
        "plugin": "gradle",
        "source": ".",
        "build-attributes": ["self-contained"],
    },
    "org-apache-commons-commons-text-1-11-0": {
        "after": ["org-apache-commons-commons-lang3-rel-commons-lang-3-13-0"],
        "plugin": "gradle",
        "gradle-task": "publish",
        "source": "https://gitbox.apache.org/repos/asf/commons-text",
        "source-tag": "1.11.0",
        "source-type": "git",
        "build-attributes": ["self-contained"],
    },
    "org-slf4j-slf4j-api-2-0-9": {
        "plugin": "gradle",
        "gradle-task": "publish",
        "source": "https://github.com/qos-ch/slf4j.git",
        "source-tag": "2.0.9",
        "source-type": "git",
        "build-attributes": ["self-contained"],
    },
    "org-apache-commons-commons-lang3-rel-commons-lang-3-13-0": {
        "plugin": "gradle",
        "gradle-task": "publish",
        "source": "http://gitbox.apache.org/repos/asf/commons-lang.git",
        "source-tag": "rel/commons-lang-3.13.0",
        "source-type": "git",
        "build-attributes": ["self-contained"],
    },
}


def test_parse_nodes(gradle_repo):
    source_dir = Path(__file__).parent / "test_gradle"
    tgf = (source_dir / "gradle-deps.tgf").read_text()
    nodes = tgf.split("#")[0].strip().splitlines()

    artifacts = gradle._parse_nodes(nodes, gradle_repo)

    assert artifacts == EXPECTED_NODE_ARTIFACTS


def test_create_parts():
    source_dir = Path(__file__).parent / "test_gradle"
    tgf = (source_dir / "gradle-deps.tgf").read_text()

    artifacts = EXPECTED_NODE_ARTIFACTS
    edges = tgf.split("#")[1].strip().splitlines()

    parts = gradle._create_parts(artifacts, edges)
    assert parts == EXPECTED_PARTS
