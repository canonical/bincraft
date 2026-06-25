# -*- Mode:Python; indent-tabs-mode:nil; tab-width:4 -*-
#
# Copyright 2026 Canonical Ltd.
#
# This program is free software; you can redistribute it and/or
# modify it under the terms of the GNU Lesser General Public
# License version 3 as published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
# Lesser General Public License for more details.
#
# You should have received a copy of the GNU Lesser General Public License
# along with this program.  If not, see <http://www.gnu.org/licenses/>.

import os
import shutil
import subprocess
import textwrap
from pathlib import Path

import craft_parts
import pytest
import yaml
from craft_parts import Features, LifecycleManager, Step


@pytest.fixture
def partitions():
    if Features().enable_partitions:
        return ["default", "mypart", "yourpart"]
    return None


@pytest.fixture
def new_dir(tmp_path):
    """Change to a new temporary directory."""
    cwd = Path.cwd()
    os.chdir(tmp_path)

    yield tmp_path

    os.chdir(cwd)


@pytest.fixture
def testing_source_dir(new_dir):
    source_location = Path(__file__).parent / "test_maven"
    shutil.copytree(source_location, new_dir, dirs_exist_ok=True)
    return Path(new_dir)


def test_maven_plugin(new_dir, testing_source_dir, partitions):
    parts_yaml = textwrap.dedent(
        f"""
        parts:
          foo:
            plugin: maven
            source: {testing_source_dir}
            maven-compatible-versions:
                - 1.1.1
                - 3.1.4
            maven-required-poms:
                - group: org.apache.maven.plugins
                  artifact: maven-compiler-plugin
                  version: 3.13.0
                  compat_versions:
                    - 3.10.1
                - group: org.apache.maven.plugins
                  artifact: maven-deploy-plugin
                  version: 3.1.4
                  compat_versions:
                    - 3.1.2
            build-packages:
            - default-jdk
            - maven
            - libmaven-resources-plugin-java
            - libmaven-compiler-plugin-java
            - libmaven-jar-plugin-java
            - libmaven-install-plugin-java
            - libmaven-deploy-plugin-java
            - libsurefire-java
        """
    )
    parts = yaml.safe_load(parts_yaml)

    from bincraft.plugins.sourcecraft.maven_plugin import MavenPlugin

    craft_parts.plugins.register({"maven": MavenPlugin})

    lf = LifecycleManager(
        parts,
        application_name="bincraft",
        cache_dir=new_dir,
        work_dir=new_dir,
        partitions=partitions,
    )
    actions = lf.plan(Step.PRIME)

    with lf.action_executor() as ctx:
        ctx.execute(actions)

    prime_dir = lf.project_info.prime_dir
    java_binary = Path("/usr/bin/java")
    assert java_binary.is_file()

    # Jar file was copied to /usr/share/java and is valid
    output = subprocess.check_output(
        [str(java_binary), "-jar", f"{prime_dir}/usr/share/java/HelloWorld-1.0.jar"],
        text=True,
    )
    assert output.strip() == "Hello from Maven-built Java"

    # The symlink in maven repository is valid and points to the correct jar file
    output = subprocess.check_output(
        [
            str(java_binary),
            "-jar",
            f"{prime_dir}/usr/share/maven-repo/sample/HelloWorld/1.0/HelloWorld-1.0.jar",
        ],
        text=True,
    )
    assert output.strip() == "Hello from Maven-built Java"

    # Relocation poms were created for the compatible versions
    assert (
        prime_dir / "usr/share/maven-repo/sample/HelloWorld/1.1.1/HelloWorld-1.1.1.pom"
    ).is_file()
    assert (
        prime_dir / "usr/share/maven-repo/sample/HelloWorld/3.1.4/HelloWorld-3.1.4.pom"
    ).is_file()
