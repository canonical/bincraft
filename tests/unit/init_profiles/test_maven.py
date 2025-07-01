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

import pytest
from sourcecraft.init_profiles import maven

POM_SCM_TEMPLATE = """
<project>
    <scm>
        <connection>git@github.com:backpaper0/hello-maven-central.git</connection>
        <developerConnection>git@github.com:backpaper0/hello-maven-central.git</developerConnection>
        {url_el}
        {tag_el}
    </scm>
</project>
"""


@pytest.mark.parametrize(
    ("url", "tag", "expected_url", "expected_tag"),
    [
        pytest.param(
            "https://github.com/backpaper0/hello-maven-central",
            "v1.0",
            "https://github.com/backpaper0/hello-maven-central",
            "v1.0",
            id="url and tag",
        ),
        pytest.param(
            "https://github.com/backpaper0/hello-maven-central",
            None,
            "https://github.com/backpaper0/hello-maven-central",
            None,
            id="url and no tag",
        ),
        pytest.param(
            None,
            None,
            "unknown-source-url",
            None,
            id="no url and no tag",
        ),
    ],
)
def test_get_url_and_tag(tmp_path, url, tag, expected_url, expected_tag):
    url_el = f"<url>{url}</url>" if url else ""
    tag_el = f"<tag>{tag}</tag>" if tag else ""
    pom = tmp_path / "pom.xml"
    pom.write_text(POM_SCM_TEMPLATE.format(url_el=url_el, tag_el=tag_el))

    obtained_url, obtained_tag = maven._get_url_and_tag(pom)

    assert obtained_url == expected_url
    assert obtained_tag == expected_tag


def test_get_url_and_tag_no_scm(tmp_path):
    pom = tmp_path / "pom.xml"
    pom.write_text("""<project></project>""")

    url, tag = maven._get_url_and_tag(pom)
    assert url == "unknown-source-url"
    assert tag is None


@pytest.fixture
def hello_pom(tmp_path):
    pom = (
        tmp_path
        / "io/github/backpaper0/hello/hello-maven-central/1.2.0/hello-maven-central-1.2.0.pom"
    )
    pom.parent.mkdir(parents=True)

    source_pom = Path(__file__).parent / "test_maven/hello-maven-central-1.2.0.pom"
    shutil.copy(source_pom, pom)

    return pom


# Expected artifacts from the set of nodes listed in "test_maven/deps.tgf".
# The numbers are opaque identifiers for each artifact.
EXPECTED_NODE_ARTIFACTS = {
    483669346: maven.MavenArtifact(
        group_id="io.github.backpaper0.hello",
        artifact_id="hello-maven-central",
        version="1.2.0",
        url="https://github.com/backpaper0/hello-maven-central",
        main_project=False,
    ),
    1559783274: maven.MavenArtifact(
        group_id="org.starcraft",
        artifact_id="java-craft-hello",
        version="0.1.0",
        url=".",
        main_project=True,
    ),
}


def test_parse_nodes(tmp_path, hello_pom):
    source_dir = Path(__file__).parent / "test_maven"
    tgf = (source_dir / "deps.tgf").read_text()
    nodes = tgf.split("#")[0].splitlines()

    artifacts = maven._parse_nodes(nodes, tmp_path)

    assert artifacts == EXPECTED_NODE_ARTIFACTS


def test_create_parts(tmp_path, hello_pom):
    source_dir = Path(__file__).parent / "test_maven"
    tgf = (source_dir / "deps.tgf").read_text()

    artifacts = EXPECTED_NODE_ARTIFACTS
    edges = tgf.split("#")[1].strip().splitlines()

    parts = maven._create_parts(artifacts, edges)
    assert parts == {
        "java-hello-maven-central": {
            "plugin": "maven-use",
            "source": "https://github.com/backpaper0/hello-maven-central",
            "source-tag": "1.2.0",
            "source-type": "git",
            "build-attributes": ["self-contained"],
        },
        "java-java-craft-hello": {
            "after": ["java-hello-maven-central"],
            "build-packages": maven.DEFAULT_BUILD_PACKAGES,
            "plugin": "maven",
            "source": ".",
            "build-attributes": ["self-contained"],
        },
    }
