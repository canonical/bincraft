#  This file is part of bincraft.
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
"""Bincraft Maven Plugin."""

from __future__ import annotations

import re
from collections.abc import Iterator
from pathlib import Path
from textwrap import dedent
from typing import TYPE_CHECKING, Literal, cast

from craft_parts import errors
from craft_parts.plugins import validator
from craft_parts.plugins.properties import PluginProperties
from overrides import override  # type: ignore[reportUnknownVariableType]
from pydantic import BaseModel
from typing_extensions import override as typing_override

from bincraft.plugins.base_plugin import BincraftPlugin

if TYPE_CHECKING:
    from bincraft import models

SETTINGS_TEMPLATE = dedent("""\
    <?xml version="1.0" encoding="UTF-8"?>
    <settings xmlns="http://maven.apache.org/SETTINGS/1.0.0"
            xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
            xsi:schemaLocation="http://maven.apache.org/SETTINGS/1.0.0 http://maven.apache.org/xsd/settings-1.0.0.xsd">
        <interactiveMode>false</interactiveMode>
        <offline>false</offline>
        <mirrors>
            <mirror>
                <id>mirror</id>
                <mirrorOf>*</mirrorOf>
                <url>file://{mirror_repository}</url>
            </mirror>
        </mirrors>
        <localRepository>{local_repository}</localRepository>
    </settings>
""")

POM_TEMPLATE = dedent("""\
    <?xml version="1.0" encoding="UTF-8"?>
    <project>
    <modelVersion>4.0.0</modelVersion>
    <groupId>{group}</groupId>
    <artifactId>{artifact}</artifactId>
    <version>{compat_version}</version>
    <packaging>pom</packaging>
    <distributionManagement>
        <relocation>
            <groupId>{group}</groupId>
            <artifactId>{artifact}</artifactId>
            <version>{version}</version>
        </relocation>
    </distributionManagement>
    </project>
""")


def _create_compat_pom(
    group: str, artifact: str, version: str, compat_version: str
) -> str:
    """Create a POM file for a compatible version of an artifact.

    :param group: The group ID of the artifact.
    :param artifact: The artifact ID of the artifact.
    :param version: The original version of the artifact.
    :param compat_version: The compatible version to create a POM for.
    """
    return POM_TEMPLATE.format(
        group=group,
        artifact=artifact,
        version=version,
        compat_version=compat_version,
    )


def _create_maven_settings(local_repository: Path, mirror_repository: Path) -> str:
    """Create a Maven configuration file.

    The settings file contains additional configuration for Maven.

    :param local_repository: The path to the local Maven repository.
    :param mirror_repository: The path to the Maven mirror repository.

    :return: Configuration file content
    """
    return SETTINGS_TEMPLATE.format(
        local_repository=local_repository,
        mirror_repository=mirror_repository,
    )


class RequiredPom(BaseModel):
    """A compatible version of a Maven artifact.

    :param group: The group ID of the artifact.
    :param artifact: The artifact ID of the artifact.
    :param version: The original version of the artifact.
    :param compat_versions: A list of compatible versions to create POMs for.

    This class is used to specify compatible versions of Maven artifacts that
    should be published to the local Maven repository.
    The `compat_versions` list allows for multiple compatible versions
    to be specified for a single artifact. This allows to build upstream projects
    against Debian java packages.

    Example:
        maven_required_poms:
            - group: org.apache.maven.plugins
              artifact: maven-compiler-plugin
              version: debian
              compat_versions:
                - 3.10.0
                - 3.9.0

    """

    group: str
    artifact: str
    version: str
    compat_versions: list[str]


class MavenPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the bincraft maven plugin."""

    plugin: Literal["maven"] = "maven"

    maven_skip_test_build: bool = True
    maven_parameters: list[str] = []
    maven_compatible_versions: list[str] = []
    maven_modules: list[str] = []
    maven_lax_checksums: bool = True
    maven_source_date_epoch: str | None = (
        "2026-01-01T00:00:00Z"  # ISO 8601 date string for reproducible builds
    )
    maven_required_poms: list[RequiredPom] = []

    # part properties required by the plugin
    source: str  # pyright: ignore[reportGeneralTypeIssues]


class MavenPluginEnvironmentValidator(validator.PluginEnvironmentValidator):
    """Check the execution environment for the maven plugin."""

    @override
    def validate_environment(
        self, *, part_dependencies: list[str] | None = None
    ) -> None:
        """Ensure the environment contains dependencies needed by the plugin.

        :param part_dependencies: A list of the parts this part depends on.
        :raises PluginEnvironmentValidationError: If maven is invalid.
        """
        version = self.validate_dependency(
            dependency="mvn",
            plugin_name="maven",
            part_dependencies=part_dependencies,
        )
        if not re.match(r"(\x1b\[1m)?Apache Maven ", version) and (
            part_dependencies is None or "maven-deps" not in part_dependencies
        ):
            raise errors.PluginEnvironmentValidationError(
                part_name=self._part_name,
                reason=f"invalid maven version {version!r}",
            )


class MavenPlugin(BincraftPlugin):
    """A plugin to build and publish Maven projects per the bincraft filesystem layout.

    Publishes jars to /usr/share/java/ and the Maven repository to
    /usr/share/maven-repo following the bincraft filesystem layout requirements.
    """

    properties_class = MavenPluginProperties
    validator_class = MavenPluginEnvironmentValidator

    @override
    def get_build_snaps(self) -> set[str]:
        """Return a set of required snaps to install in the build environment."""
        return set()

    @override
    def get_build_packages(self) -> set[str]:
        """Return a set of required packages to install in the build environment."""
        return set()

    @override
    def get_build_environment(self) -> dict[str, str]:
        """Return a dictionary with the environment to use in the build step."""
        return {}

    @override
    def get_build_commands(self) -> list[str]:
        """Return a list of commands to run during the build step."""
        options = cast(MavenPluginProperties, self._options)

        settings_path = str(
            self._part_info.part_build_subdir / ".parts/.m2/settings.xml"
        )

        mvn_cmd = ["mvn", "-s", settings_path]

        # Reproducible builds
        if options.maven_source_date_epoch:
            mvn_cmd.append(
                f'-Dproject.build.outputTimestamp="{options.maven_source_date_epoch}"'
            )

        # Skip tests - either do not build them altogether
        # or skip running the tests
        if options.maven_skip_test_build:
            mvn_cmd.append("-Dmaven.test.skip=true")
        else:
            mvn_cmd.append("-DskipTests")

        # Restrict to specific modules
        if options.maven_modules:
            mvn_cmd.extend(["--projects", ",".join(options.maven_modules)])

        if options.maven_lax_checksums:
            mvn_cmd.append("--lax-checksums")

        mvn_cmd.append(
            f"-DaltDeploymentRepository=local::default::file://{self._deploy_repository_path()}"
        )
        mvn_cmd.append("deploy")
        mvn_cmd.extend(options.maven_parameters)

        return [
            *self._create_maven_settings_commands(
                settings_path,
                _create_maven_settings(
                    self._local_repository_path(), self._mirror_repository_path()
                ),
            ),
            *self._create_write_poms_commands(options.maven_required_poms),
            *self._prepare_repository_commands(),
            " ".join(mvn_cmd),
            rf"""find "{self._deploy_repository_path()}" -name "*.jar" -exec chmod -x {{}} \;""",
            self._get_move_jars_command(),
            *self._get_compatible_version_commands(
                self._deploy_repository_path(), options
            ),
        ]

    def _prepare_repository_commands(self) -> list[str]:
        """Prepare the mirror Maven repository.

        Copy the contents of the common Maven repository and any Maven artifacts
        published by dependent parts to the mirror repository.
        """
        return [
            dedent(f"""
                    cp -a -r -L "{self._common_repository_path()}/." \\
                                "{self._mirror_repository_path()}/"
                   """),
            dedent(f"""
                    [ -d \"$CRAFT_STAGE/usr/share/maven-repo\" ] && \\
                    cp -a -r -L "$CRAFT_STAGE/usr/share/maven-repo/." \\
                                "{self._mirror_repository_path()}/"
                   """),
        ]

    def _local_repository_path(self) -> Path:
        """Return the path to the local Maven repository."""
        return self._part_info.part_build_subdir / ".parts/.m2/"

    def _mirror_repository_path(self) -> Path:
        """Return the path to the Maven mirror repository."""
        return self._part_info.part_build_subdir / ".parts/mirror/"

    def _common_repository_path(self) -> Path:
        """Return the path to the Maven common repository."""
        return Path("/usr/share/maven-repo")

    def _deploy_repository_path(self) -> Path:
        """Return the path to the Maven deploy repository."""
        return self._part_info.part_install_dir / "usr/share/maven-repo"

    def _jar_install_path(self) -> Path:
        """Return the path to the directory where jar files will be installed."""
        return self._part_info.part_install_dir / "usr/share/java"

    def _create_maven_settings_commands(
        self, settings_path: str, settings: str
    ) -> list[str]:
        return [
            f'mkdir -p $(dirname "{settings_path}")',
            dedent(f"""cat > "{settings_path}" <<SETTINGS_EOF
{settings}
SETTINGS_EOF
"""),
        ]

    def _get_move_jars_command(
        self,
    ) -> str:
        """Move jar files under /usr/share/java."""
        return dedent(f"""
                mkdir -p "{self._jar_install_path()}"
                for jar in $(find "{self._deploy_repository_path()}" -name "*.jar" -printf "%P\n"); do
                    symlink=$(echo "$jar" | sed -E -e 's|[^/]+/|../|g' -e 's|[^/]+$|../java/&|')
                    jarname=$(basename "$jar")
                    directory=$(dirname "$jar")
                    mv "{self._deploy_repository_path()}/$jar" "{self._jar_install_path()}/"
                    (cd "{self._deploy_repository_path()}/$directory" && ln -s "$symlink" "$jarname")
                done
            """)

    def _write_pom_commands(self, pom: RequiredPom) -> Iterator[str]:
        """Create commands to write a POM file to the mirror Maven repository."""
        for compat_version in pom.compat_versions:
            pom_path = (
                self._mirror_repository_path()
                / pom.group.replace(".", "/")
                / pom.artifact
                / compat_version
            )
            pom_file = pom_path / f"{pom.artifact}-{compat_version}.pom"
            pom_content = _create_compat_pom(
                group=pom.group,
                artifact=pom.artifact,
                version=pom.version,
                compat_version=compat_version,
            )
            yield dedent(f"""
                mkdir -p "{pom_path}"
                if [ ! -f "{pom_file}" ]; then
                    cat > "{pom_file}" <<POM_FILE_EOF
{pom_content}
POM_FILE_EOF
                    md5sum "{pom_file}" | cut -d' ' -f1 \\
                            > "{pom_file}.md5"
                    sha1sum "{pom_file}" | cut -d' ' -f1 \\
                            > "{pom_file}.sha1"

                fi
            """)

    def _create_write_poms_commands(
        self, required_poms: list[RequiredPom]
    ) -> list[str]:
        """Create commands to write default POM files for required Maven plugins to the local repository.

        Debian packages provide default "debian" version. We assume that we may use
        those to build the required packages.
        """
        pom_write_command_generators = [
            self._write_pom_commands(pom) for pom in required_poms
        ]
        return [
            f'mkdir -p "{self._mirror_repository_path()}"',
            *[
                command
                for generator in pom_write_command_generators
                for command in generator
            ],
        ]

    def _get_compatible_version_commands(
        self,
        maven_repo_dir: Path,
        options: MavenPluginProperties,
    ) -> list[str]:
        """Generate commands to publish stub POMs for compatible versions.

        The command finds all published artifacts and creates a stub pom
        for each of those.
        """
        if not options.maven_compatible_versions:
            return []

        return [
            dedent(f"""\
                    # Publish stub POMs for compatible versions
                    find "{maven_repo_dir}" -name '*.pom' | while read pom; do
                        # Extract groupId, artifactId, version from installed POM path
                        # Maven layout: .../groupId.path/artifactId/version/artifact-version.pom
                        ver=$(basename "$(dirname "$pom")")
                        art=$(basename "$(dirname "$(dirname "$pom")")")
                        grp_path=$(dirname "$(dirname "$(dirname "$pom")")")
                        grp_path="${{grp_path#{maven_repo_dir}/}}"
                        grp="${{grp_path//\\//.}}"
                        for compat_ver in {" ".join(options.maven_compatible_versions)}; do
                            compat_dir="{maven_repo_dir}/$grp_path/$art/$compat_ver"
                            mkdir -p "$compat_dir"
                            stub="$compat_dir/$art-$compat_ver.pom"
                            if [ -f "$stub" ]; then
                                continue
                            fi
                            cat > "$stub" <<STUBPOM
                <?xml version="1.0" encoding="UTF-8"?>
                <project>
                <modelVersion>4.0.0</modelVersion>
                <groupId>$grp</groupId>
                <artifactId>$art</artifactId>
                <version>$compat_ver</version>
                <packaging>pom</packaging>
                <distributionManagement>
                    <relocation>
                    <groupId>$grp</groupId>
                    <artifactId>$art</artifactId>
                    <version>$ver</version>
                    </relocation>
                </distributionManagement>
                </project>
                STUBPOM
                        md5sum $compat_dir/$art-$compat_ver.pom | cut -d' ' -f1 \\
                                > $compat_dir/$art-$compat_ver.pom.md5
                        sha1sum $compat_dir/$art-$compat_ver.pom | cut -d' ' -f1 \\
                                > $compat_dir/$art-$compat_ver.pom.sha1

                        done
                    done
            """),
        ]

    @typing_override
    @classmethod
    def get_slices(
        cls, primed_files: set[Path], part_name: str, *, is_multi_part: bool
    ) -> dict[str, models.Slice]:
        return {}
