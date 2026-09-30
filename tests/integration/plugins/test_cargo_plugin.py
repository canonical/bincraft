# -*- Mode:Python; indent-tabs-mode:nil; tab-width:4 -*-
#
# Copyright 2026 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU General Public License version 3 as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License
# along with this program.  If not, see <http://www.gnu.org/licenses/>.

"""Integration tests for the Bincraft Cargo plugin.

These tests execute the plugin's generated build commands against a real
Rust toolchain, verifying binary installation, registry publication, and
the cross-part vendoring mechanism end to end.
"""

import os
import shutil
import subprocess
import textwrap

import pytest
from bincraft.plugins.cargo import CargoPlugin, _plugin
from bincraft.plugins.cargo._plugin import CARGO_REGISTRY_DIR
from craft_parts import Part, PartInfo, ProjectInfo

BINARY_CARGO_TOML = textwrap.dedent(
    """\
    [package]
    name = "my-bin"
    version = "1.2.3"
    edition = "2021"

    [dependencies]
    """
)

LIBRARY_CARGO_TOML = textwrap.dedent(
    """\
    [package]
    name = "my-lib"
    version = "0.4.2"
    edition = "2021"

    [lib]
    name = "my_lib"

    [dependencies]
    """
)

DEPENDENT_CARGO_TOML = textwrap.dedent(
    """\
    [package]
    name = "dep-bin"
    version = "0.1.0"
    edition = "2021"

    [dependencies]
    my-lib = "0.4.2"
    """
)


@pytest.fixture(autouse=True)
def _isolate_cwd(tmp_path, monkeypatch):
    """Run each test in its own directory.

    ``PartInfo`` derives its part directories from the current working
    directory, so isolating the cwd keeps the build/install dirs of each
    test separate and avoids cross-test contamination.
    """
    monkeypatch.chdir(tmp_path)


@pytest.fixture
def sandbox_registry(monkeypatch, tmp_path):
    """Redirect the system cargo registry into the test sandbox.

    The plugin merges the system cargo registry at
    ``/usr/share/cargo/registry`` into the registry cargo resolves
    dependencies from.  The registry location is read at command
    generation time, so pointing it at a directory under ``tmp_path``
    keeps the generated commands (and the executed ones) hermetic.
    """
    registry = tmp_path / "system-registry"
    monkeypatch.setattr(_plugin, "SYSTEM_CARGO_REGISTRY_DIR", registry)
    return registry


def _make_part_info(tmp_path, part_name: str = "my-part") -> PartInfo:
    """Create a PartInfo rooted at ``tmp_path``."""
    cache_dir = tmp_path / "cache"
    cache_dir.mkdir(exist_ok=True)
    return PartInfo(
        project_info=ProjectInfo(
            application_name="test",
            cache_dir=cache_dir,
        ),
        part=Part(part_name, {}),
    )


def _make_plugin(part_info, properties=None):
    """Instantiate a CargoPlugin with the given (or default) properties."""
    properties = properties or {"source": "."}
    props = CargoPlugin.properties_class.unmarshal(properties)
    return CargoPlugin(properties=props, part_info=part_info)


def _write_crate(part_info, cargo_toml, *, src_files=None):
    """Write a Cargo.toml and optional source files into the build dir."""
    build_dir = part_info.part_build_subdir
    build_dir.mkdir(parents=True, exist_ok=True)
    (build_dir / "Cargo.toml").write_text(cargo_toml)

    for rel_path, content in (src_files or {}).items():
        target = build_dir / rel_path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)


def _run_build_commands(part_info, plugin):
    """Execute the plugin's build commands against the real build tree.

    The commands are run with ``bash -e`` the same way craft-parts runs
    them, with the plugin's build environment applied.
    """
    env = os.environ.copy()
    env.update(plugin.get_build_environment())
    proc = subprocess.run(
        ["bash", "-e", "-c", "\n".join(plugin.get_build_commands())],
        cwd=part_info.part_build_subdir,
        env=env,
        capture_output=True,
        text=True,
        timeout=600,
        check=False,
    )
    assert proc.returncode == 0, f"build failed:\n{proc.stdout}\n{proc.stderr}"


requires_rust = pytest.mark.skipif(
    shutil.which("cargo") is None or shutil.which("rustc") is None,
    reason="cargo and rustc are required to execute build commands",
)


@requires_rust
def test_end_to_end_binary_crate(tmp_path, sandbox_registry):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": 'fn main() { println!("hello from my-bin"); }\n'},
    )
    plugin = _make_plugin(part_info, {"source": "."})

    _run_build_commands(part_info, plugin)

    # the binary is installed to usr/bin (FHS) and runs
    binary = part_info.part_install_dir / "usr" / "bin" / "my-bin"
    assert binary.is_file()
    run = subprocess.run([binary], capture_output=True, text=True, check=True)
    assert run.stdout == "hello from my-bin\n"

    # the packaged crate is published to the registry shipped in the artifact
    published = part_info.part_install_dir / CARGO_REGISTRY_DIR / "my-bin-1.2.3"
    assert (published / "Cargo.toml").is_file()
    assert (published / ".cargo-checksum.json").read_text() == '{"files":{}}\n'


@requires_rust
def test_end_to_end_library_dependency_chain(tmp_path, sandbox_registry):
    # part 1: a library crate is published to the part's registry
    lib_info = _make_part_info(tmp_path, part_name="lib-part")
    _write_crate(
        lib_info,
        LIBRARY_CARGO_TOML,
        src_files={
            "src/lib.rs": 'pub fn greet() -> &\'static str { "vendored greeting" }\n'
        },
    )
    lib_plugin = _make_plugin(lib_info, {"source": "."})
    _run_build_commands(lib_info, lib_plugin)

    assert (lib_info.part_install_dir / CARGO_REGISTRY_DIR / "my-lib-0.4.2").is_dir()

    # the library becomes visible to later parts once its install tree is
    # staged (the stage step copies the part's install directory)
    stage_registry = lib_info.stage_dir / CARGO_REGISTRY_DIR
    stage_registry.parent.mkdir(parents=True, exist_ok=True)
    shutil.copytree(
        lib_info.part_install_dir / CARGO_REGISTRY_DIR,
        stage_registry,
        symlinks=True,
    )

    # part 2: a binary crate resolves the library from the merged registry
    # (this is the plugin's cross-part vendoring mechanism)
    dep_info = _make_part_info(tmp_path, part_name="dep-part")
    _write_crate(
        dep_info,
        DEPENDENT_CARGO_TOML,
        src_files={"src/main.rs": 'fn main() { println!("{}", my_lib::greet()); }\n'},
    )
    dep_plugin = _make_plugin(dep_info, {"source": "."})
    _run_build_commands(dep_info, dep_plugin)

    binary = dep_info.part_install_dir / "usr" / "bin" / "dep-bin"
    assert binary.is_file()
    run = subprocess.run([binary], capture_output=True, text=True, check=True)
    assert run.stdout == "vendored greeting\n"
