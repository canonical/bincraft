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
"""Functions for the "maven" init profile."""

import dataclasses
import pathlib
import re
import subprocess
from tempfile import mkdtemp
from typing import Any
from xml.etree import ElementTree as ET

import craft_cli
import yaml
from craft_application.util import dump_yaml

# Build packages including Maven itself, the JDK, and commonly-used plugins
DEFAULT_BUILD_PACKAGES = [
    "default-jdk",
    "maven",
    "libmaven-resources-plugin-java",
    "libmaven-compiler-plugin-java",
    "libmaven-jar-plugin-java",
    "libmaven-install-plugin-java",
    "libmaven-deploy-plugin-java",
    "libmaven-shade-plugin-java",
    "libmaven-source-plugin-java",
    "libmaven-javadoc-plugin-java",
    "libsurefire-java",
]


def get_maven_project_parts(name: str, project_dir: pathlib.Path) -> str:  # noqa: ARG001 (unused arg)
    """Generate the YAML for the parts for the project at ``project_dir`` and its dependencies."""
    tmpdir = pathlib.Path(mkdtemp())
    deps_file = tmpdir / "deps.tgf"

    try:
        # Use Maven's dependency tree plugin to generate a TGF file with packages
        # and their relationships.
        subprocess.run(
            [
                "mvn",
                "dependency:tree",
                f"-Dmaven.repo.local={tmpdir}",
                f"-DoutputFile={deps_file}",
                "-DoutputType=tgf",
                "--batch-mode",  # to disable color output
            ],
            check=True,
            cwd=project_dir,
            capture_output=True,
            text=True,
        )
    except OSError as err:
        raise craft_cli.CraftError(
            "Maven is not installed",
            resolution="Install 'maven' before proceeding",
        ) from err
    except subprocess.CalledProcessError as err:
        raise craft_cli.CraftError(
            message="Failed to call Maven to generate the dependency tree",
            details=err.stdout,
        )

    nodes, edges = [i.strip().splitlines() for i in deps_file.read_text().split("#")]

    artifacts = _parse_nodes(nodes, tmpdir)
    parts = _create_parts(artifacts, edges)

    try:
        part_str = dump_yaml({"parts": parts})
    except yaml.YAMLError as err:
        raise craft_cli.CraftError(
            message="Failed to process the Maven sources.",
        ) from err

    return part_str


@dataclasses.dataclass
class MavenArtifact:
    """A single Maven artifact."""

    group_id: str
    artifact_id: str
    version: str
    url: str
    main_project: bool

    @property
    def part_name(self) -> str:
        """The name that the part representing this artifact should have."""
        return f"java-{self.artifact_id}"


ArtifactDict = dict[int, MavenArtifact]


def _parse_nodes(nodes: list[str], repo: pathlib.Path) -> ArtifactDict:
    """Parse the nodes of a TGF file into a dictionary of IDs to artifacts.

    :param nodes: the lines from the TGF file representing the artifacts
    :param repo: the directory where the dependency plugin put the dependencies.

    """
    result = ArtifactDict()

    # The lines describing nodes (artifacts) have the following format:
    # integer-id group-id:artifact-id:artifact-type:version[:dependency-type][ (modifier)]
    # Example:
    # 1074868579 com.fasterxml.jackson.core:jackson-core:jar:2.11.1:compile (optional)
    for line in nodes:
        str_id, value, *_ = line.split(" ")
        elements = value.split(":")

        # The main project doesn't have a field for the dependency type
        main_project_elements = 4
        main_project = len(elements) == main_project_elements

        group_id = elements[0]
        artifact_id = elements[1]
        version = elements[3]

        if main_project:
            url = "."
        else:
            # Get the URL, and possibly the tag, for the dependency from its pom
            # format is org/my/company/artifactid/version/artifactid-version.pom
            pom_name = f"{artifact_id}-{version}.pom"
            pom = repo / group_id.replace(".", "/") / artifact_id / version / pom_name
            url, tag = _get_url_and_tag(pom)
            if tag:
                version = tag

        artifact = MavenArtifact(group_id, artifact_id, version, url, main_project)
        result[int(str_id)] = artifact

    return result


PartType = dict[str, Any]


def _create_parts(artifacts: ArtifactDict, edges: list[str]) -> dict[str, PartType]:
    """Create parts from the artifacts and the description of their dependencies.

    :param artifacts: The map of artifacts created by ``_parse_nodes()``.
    :param edges: The lines from the TGF file describing the artifact dependencies.
    """
    parts: dict[str, PartType] = {}
    for artifact in artifacts.values():
        part: PartType = {"source": artifact.url}
        if artifact.main_project:
            part["plugin"] = "maven"
            part["build-packages"] = DEFAULT_BUILD_PACKAGES[:]
        else:
            part["source-type"] = "git"
            part["source-tag"] = artifact.version
            part["plugin"] = "maven-use"
        part["build-attributes"] = ["self-contained"]
        parts[artifact.part_name] = part

    for edge in edges:
        id1, id2 = [int(i) for i in edge.split(" ")[:2]]
        art1 = artifacts[id1]
        art2 = artifacts[id2]

        parts[art1.part_name].setdefault("after", []).append(art2.part_name)

    return parts


def _get_url_and_tag(pom: pathlib.Path) -> tuple[str, str | None]:
    """Read URL and tag information for a project from its pom."""
    project = ET.fromstring(pom.read_text())  # noqa: S314 (unsafe parsing with ElementTree)

    namespaces = {}
    if match := re.search("{(.*)}", project.tag):
        namespace = match.group(1)
        namespaces = {"": namespace}

    url = "unknown-source-url"

    scm = project.find(".//scm", namespaces)
    if scm is None:
        return url, None

    url_el = scm.find("url", namespaces)
    if url_el is not None and url_el.text is not None:
        url = url_el.text

    tag = None
    tag_el = scm.find("tag", namespaces)
    if tag_el is not None:
        tag = tag_el.text

    return url, tag
