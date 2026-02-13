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
"""Functions for the "gradle" init profile."""

import dataclasses
import subprocess
from pathlib import Path
from tempfile import mkdtemp
from typing import Any

import craft_cli
import yaml
from craft_application.util import dump_yaml
from lxml import etree

from .utils.pom_utils import (
    get_parent_coordinates,
    parse_scm,
)

DEFAULT_BUILD_PACKAGES = [
    "default-jdk",
]
DEFAULT_BUILD_SNAPS = [
    "gradle",
]


_XML_PARSER = etree.XMLParser(
    # Attempt to recover if an error is encountered
    recover=True,
    # Entities can resolve into zip-bomb-like packages, so ignore them
    resolve_entities=False,
    # Removing blank text allows the `pretty_print` kwarg to work later
    remove_blank_text=True,
    no_network=True,
    remove_comments=False,
)


def get_gradle_project_parts(
    _: str,
    project_dir: Path,
) -> str:
    """Generate the YAML for the parts for the project at ``project_dir`` and its dependencies."""
    tmpdir = Path(mkdtemp())
    deps_file = tmpdir / "gradle-deps.tgf"

    init_script = Path(__file__).parent / "gradle" / "init.gradle"
    gradle = "./gradlew" if (project_dir / "gradlew").exists() else "gradle"
    try:
        # Use gradle task to generate a TGF file with packages
        # and their relationships.
        subprocess.run(
            [
                gradle,
                "-p",
                project_dir,
                "-g",
                tmpdir / ".gradle",
                "--init-script",
                init_script,
                f"-DoutputFile={deps_file}",
                "dependencyGraph",
                "--no-daemon",
                "--info",
            ],
            check=True,
            cwd=project_dir,
            capture_output=True,
            text=True,
        )
    except OSError as err:
        raise craft_cli.CraftError(
            "Gradle is not installed",
            resolution="Install 'gradle' before proceeding",
        ) from err
    except subprocess.CalledProcessError as err:
        raise craft_cli.CraftError(
            message="Failed to call Gradle to generate the dependency tree",
            details=err.stderr or err.stdout,
        )

    nodes, edges = [i.strip().splitlines() for i in deps_file.read_text().split("#")]

    artifacts = _parse_nodes(nodes, tmpdir)
    parts = _create_parts(artifacts, edges)

    try:
        part_str = dump_yaml({"parts": parts})
    except yaml.YAMLError as err:
        raise craft_cli.CraftError(
            message="Failed to process the Gradle sources.",
        ) from err

    return part_str


@dataclasses.dataclass
class GradleArtifact:
    """A single Gradle artifact."""

    group_id: str
    artifact_id: str
    version: str
    url: str
    main_project: bool

    @property
    def _unique_name(self) -> str:
        return f"{self.group_id}-{self.artifact_id}-{self.version}"

    @property
    def part_name(self) -> str:
        """The name that the part representing this artifact should have."""
        # uses group, artifact, and version to uniquely identify the dependency
        # (different groups may have same artifact name, or same artifact
        # may appear with different versions)
        return self._unique_name.replace(".", "-").replace("/", "-")


ArtifactDict = dict[int, GradleArtifact]


def _find_pom(
    gradle_poms: Path, group_id: str, artifact_id: str, version: str
) -> Path | None:
    pom_base = gradle_poms / group_id / artifact_id / version
    pom_name = f"{artifact_id}-{version}.pom"
    # Gradle stores poms in a random hash subdirectory
    # pom path is pom_base/<random-hash>/pom_name
    if found_poms := list(pom_base.rglob(pom_name)):
        return found_poms[0]
    return None


def _parse_nodes(nodes: list[str], repo: Path) -> ArtifactDict:
    """Parse the nodes of a TGF file into a dictionary of IDs to artifacts.

    :param nodes: the lines from the TGF file representing the artifacts
    :param repo: the directory where the gradle cache is located.

    """
    result = ArtifactDict()

    # The lines describing nodes (artifacts) have the following format:
    # node-id group-id:artifact-id:version
    # Example:
    # 1 com.fasterxml.jackson.core:jackson-core:2.11.1
    gradle_poms = repo / ".gradle" / "caches" / "modules-2" / "files-2.1"
    for line in nodes:
        str_id, value, *_ = line.split(" ")
        elements = value.split(":")

        group_id = elements[0]
        artifact_id = elements[1]
        version = elements[2]

        # The main project is the root of the tree
        is_main_project = str_id == "1"
        if is_main_project:
            url = "."
        else:
            # Get the URL, and possibly the tag, for the dependency from its pom
            pom = _find_pom(gradle_poms, group_id, artifact_id, version)
            url, tag = _get_url_and_tag(pom, gradle_poms)
            if tag:
                version = tag

        artifact = GradleArtifact(group_id, artifact_id, version, url, is_main_project)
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
        part["plugin"] = "gradle"
        if artifact.main_project:
            part["build-packages"] = DEFAULT_BUILD_PACKAGES[:]
            part["build-snaps"] = DEFAULT_BUILD_SNAPS[:]
        else:
            part["gradle-task"] = "publish"
            part["source-type"] = "git"
            part["source-tag"] = artifact.version
        part["build-attributes"] = ["self-contained"]
        parts[artifact.part_name] = part

    for edge in edges:
        id1, id2 = [int(i) for i in edge.split(" ")[:2]]
        art1 = artifacts[id1]
        art2 = artifacts[id2]

        parts[art1.part_name].setdefault("after", []).append(art2.part_name)

    return parts


def _get_url_and_tag(pom: Path | None, gradle_poms: Path) -> tuple[str, str | None]:
    """Read URL and tag information for a project from its pom."""
    if pom is None:
        return "unknown-source-url", None

    project = etree.parse(pom, parser=_XML_PARSER).getroot()

    if (scm := project.find(".//scm", project.nsmap)) is not None:
        return parse_scm(scm)

    # scm info may be inherited from another pom file specified in 'parent' element
    if parent := get_parent_coordinates(project):
        parent_pom = _find_pom(
            gradle_poms, parent.group_id, parent.artifact_id, parent.version
        )
        return _get_url_and_tag(parent_pom, gradle_poms)

    return "unknown-source-url", None
