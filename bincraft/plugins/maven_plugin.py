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

import hashlib
import re
from pathlib import Path
from textwrap import dedent
from typing import Literal, cast

from craft_parts import PartInfo, errors
from craft_parts.plugins import validator
from craft_parts.plugins.base import Plugin
from craft_parts.plugins.properties import PluginProperties
from overrides import override  # type: ignore[reportUnknownVariableType]
from pydantic import BaseModel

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


def _create_maven_settings(
    local_repository: Path, mirror_repository: Path, part_info: PartInfo
) -> Path:
    """Create a Maven configuration file.

    The settings file contains additional configuration for Maven.

    :param local_repository: The path to the local Maven repository.
    :param mirror_repository: The path to the Maven mirror repository.
    :param part_info: The part info for the part invoking Maven.

    :return: Returns a Path object to the newly created settings file.
    """
    settings_path = part_info.part_build_subdir / ".parts/.m2/settings.xml"
    settings_path.parent.mkdir(parents=True, exist_ok=True)

    settings_xml = SETTINGS_TEMPLATE.format(
        local_repository=local_repository,
        mirror_repository=mirror_repository,
    )

    settings_path.write_text(settings_xml)

    return settings_path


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


class MavenPlugin(Plugin):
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

        settings_path = self._create_settings()
        self._mirror_repository_path().mkdir(parents=True, exist_ok=True)
        self._write_default_poms(options.maven_required_poms)

        mvn_cmd = ["mvn", "-s", str(settings_path)]

        # Reproducible builds
        if options.maven_source_date_epoch:
            mvn_cmd += [
                f'-Dproject.build.outputTimestamp="{options.maven_source_date_epoch}"'
            ]

        # Skip tests - either do not build them altogether
        # or skip running the tests
        if options.maven_skip_test_build:
            mvn_cmd += ["-Dmaven.test.skip=true"]
        else:
            mvn_cmd += ["-DskipTests"]

        # Restrict to specific modules
        if options.maven_modules:
            mvn_cmd += ["--projects", ",".join(options.maven_modules)]

        if options.maven_lax_checksums:
            mvn_cmd += ["--lax-checksums"]

        mvn_cmd += [
            f"-DaltDeploymentRepository=local::file://{self._deploy_repository_path()}"
        ]
        mvn_cmd += ["deploy"]
        mvn_cmd += options.maven_parameters

        return [
            *self._prepare_repository_commands(),
            " ".join(mvn_cmd),
            self._get_move_jars_command(),
            *self._get_compatible_version_commands(
                self._deploy_repository_path(), options
            ),
        ]

    def _get_dependency_install_dirs(self) -> list[Path]:
        """Return the install/staging directories of parts this part depends on.

        In craft-parts a part's build artifacts are installed under
        ``parts/<part-name>/install`` before being staged. These directories
        can be used to consume artifacts produced by dependent parts.
        """
        parts_dir = self._part_info.project_info.dirs.parts_dir
        return [
            parts_dir / dep / "install" for dep in self._part_info.part_dependencies
        ]

    def _prepare_repository_commands(self) -> list[str]:
        """Prepare the mirror Maven repository.

        Copy the contents of the common Maven repository and any Maven artifacts
        published by dependent parts to the mirror repository.
        """
        return [
            dedent(f"""
                    cp -a -r -L "{self._common_repository_path()}/." \
                                "{self._mirror_repository_path()}/"
                   """),
            dedent(f"""
                    [ -d \"$CRAFT_STAGE/usr/share/maven-repo\" ] && \
                    cp -a -r -L "$CRAFT_STAGE/usr/share/maven-repo/." \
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

    def _create_settings(self) -> Path:
        """Create Maven settings.xml pointing to the local mirror."""
        return _create_maven_settings(
            local_repository=self._local_repository_path(),
            mirror_repository=self._mirror_repository_path(),
            part_info=self._part_info,
        )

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
                    (cd "{self._deploy_repository_path()}/$directory" && ln -s $symlink $jarname)
                done
            """)

    def _write_pom(self, pom: RequiredPom) -> None:
        """Write a POM file to the mirror Maven repository."""
        for compat_version in pom.compat_versions:
            pom_path = (
                self._mirror_repository_path()
                / pom.group.replace(".", "/")
                / pom.artifact
                / compat_version
            )
            pom_path.mkdir(parents=True, exist_ok=True)
            pom_file = pom_path / f"{pom.artifact}-{compat_version}.pom"
            if pom_file.exists():
                continue

            pom_content = _create_compat_pom(
                group=pom.group,
                artifact=pom.artifact,
                version=pom.version,
                compat_version=compat_version,
            )
            pom_file.write_text(pom_content)

            pom_bytes = pom_content.encode("utf-8")
            pom_file.with_suffix(pom_file.suffix + ".md5").write_text(
                hashlib.md5(pom_bytes).hexdigest()  # noqa: S324
            )
            pom_file.with_suffix(pom_file.suffix + ".sha1").write_text(
                hashlib.sha1(pom_bytes).hexdigest()  # noqa: S324
            )

    def _write_default_poms(self, required_poms: list[RequiredPom]) -> None:
        """Write default POM files for required Maven plugins to the local repository.

        Debian packages provide default "debian" version. We assume that we may use
        those to build the required packages.
        TODO: This can be made a plugin property.
        """
        for pom in required_poms:
            self._write_pom(pom)

    def _get_compatible_version_commands(
        self,
        maven_repo_dir: Path,
        options: MavenPluginProperties,
    ) -> list[str]:
        """Generate commands to publish stub POMs for compatible versions."""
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
                    md5sum $compat_dir/$art-$compat_ver.pom | cut -d' ' -f1 \
                            > $compat_dir/$art-$compat_ver.pom.md5
                    sha1sum $compat_dir/$art-$compat_ver.pom | cut -d' ' -f1 \
                            > $compat_dir/$art-$compat_ver.pom.sha1

                    done
                done
            """),
        ]
