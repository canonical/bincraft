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

"""Unit tests for the Bincraft Cargo plugin."""

import os
import shlex
import shutil
import subprocess
import textwrap
from pathlib import Path

import pytest
import tomlkit
from bincraft.plugins.cargo import (
    CargoPlugin,
    CargoPluginEnvironmentValidator,
    CargoPluginProperties,
)
from bincraft.plugins.cargo._plugin import CARGO_REGISTRY_DIR, SYSTEM_CARGO_REGISTRY_DIR
from craft_parts import Part, PartInfo, ProjectInfo
from craft_parts import errors as parts_errors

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

WORKSPACE_CARGO_TOML = textwrap.dedent(
    """\
    [workspace]
    members = ["crate-a", "crate-b"]
    """
)

WORKSPACE_DEFAULT_MEMBERS_CARGO_TOML = textwrap.dedent(
    """\
    [workspace]
    members = ["bin-a", "lib-b"]
    default-members = ["bin-a"]
    """
)


def _bin_crate_toml(name: str) -> str:
    """Return a minimal binary crate manifest for the given name."""
    return textwrap.dedent(
        f"""\
        [package]
        name = "{name}"
        version = "1.2.3"
        edition = "2021"
        """
    )


def _lib_crate_toml(name: str) -> str:
    """Return a minimal library crate manifest for the given name."""
    return textwrap.dedent(
        f"""\
        [package]
        name = "{name}"
        version = "0.4.2"
        edition = "2021"

        [lib]
        name = "{name.replace("-", "_")}"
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


def _write_workspace(
    part_info,
    manifest,
    *,
    bin_members=(),
    lib_members=(),
):
    """Write a workspace with the given binary and library members."""
    _write_crate(part_info, manifest)
    for name in bin_members:
        member_dir = part_info.part_build_subdir / name
        src_dir = member_dir / "src"
        src_dir.mkdir(parents=True, exist_ok=True)
        (member_dir / "Cargo.toml").write_text(_bin_crate_toml(name))
        (src_dir / "main.rs").write_text("fn main() {}\n")
    for name in lib_members:
        member_dir = part_info.part_build_subdir / name
        src_dir = member_dir / "src"
        src_dir.mkdir(parents=True, exist_ok=True)
        (member_dir / "Cargo.toml").write_text(_lib_crate_toml(name))
        (src_dir / "lib.rs").write_text("pub fn hi() {}\n")


def _install_commands(commands) -> list[str]:
    """Return the ``cargo install`` commands from a build command list."""
    return [c for c in commands if c.startswith("cargo install")]


def _merged_registry(part_info) -> Path:
    """Return the part-local merged registry directory."""
    return part_info.part_cache_dir / "cargo/registry"


def _expected_install_cmd(
    part_info,
    crate: str,
    version: str,
    *,
    bins: list[str] | None = None,
    features: list[str] | None = None,
) -> str:
    """Return the expected install command for a packaged crate."""
    registry = part_info.part_install_dir / CARGO_REGISTRY_DIR
    flags = f"--locked --no-track --path {shlex.quote(str(registry / f'{crate}-{version}'))} "
    flags += "--bins" if not bins else shlex.join(f"--bin={name}" for name in bins)
    if features:
        flags += f" --features {shlex.quote(','.join(features))}"
    return f"cargo install {crate}@{version} {flags}"


requires_rust = pytest.mark.skipif(
    shutil.which("cargo") is None,
    reason="cargo is required to inspect Cargo projects",
)

# ---------------------------------------------------------------------------
# Build environment / registry replacement
# ---------------------------------------------------------------------------


def test_build_environment(tmp_path):
    part_info = _make_part_info(tmp_path)
    plugin = _make_plugin(part_info)

    env = plugin.get_build_environment()

    # cargo's caches live in the part's cache dir so they are reused
    # across steps, and binaries install under usr (FHS)
    assert env == {
        "CARGO_BUILD_BUILD_DIR": str(part_info.part_cache_dir / "cargo/build"),
        "CARGO_HOME": str(part_info.part_cache_dir / "cargo/home"),
        "CARGO_INCREMENTAL": "0",
        "CARGO_INSTALL_ROOT": str(part_info.part_install_dir / "usr"),
        "CARGO_NET_OFFLINE": "true",
        "CARGO_TARGET_DIR": str(part_info.part_cache_dir / "cargo/target"),
    }


@requires_rust
def test_build_configures_registry_replacement(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(part_info)

    commands = plugin.get_build_commands()
    joined = "\n".join(commands)

    # The registry replacement config is written to CARGO_HOME and points
    # dependency resolution at the part's merged registry.
    assert 'mkdir -p "$CARGO_HOME"' in commands
    assert ' > "$CARGO_HOME"/config.toml' in joined
    config = tomlkit.parse(_config_toml(commands))
    assert config["source"]["local"]["directory"] == str(_merged_registry(part_info))
    assert config["source"]["crates-io"]["replace-with"] == "local"


@requires_rust
def test_build_merges_system_and_staged_registries(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(part_info)

    commands = plugin.get_build_commands()
    joined = "\n".join(commands)
    merged = shlex.quote(str(_merged_registry(part_info)))

    # the merged registry is rebuilt from scratch on every build ...
    assert f"rm -rf {merged}" in commands
    assert f"mkdir -p {merged}" in commands
    # ... and is populated from the system registry and the registry
    # staged by prerequisite parts ...
    assert (
        "for src in "
        f"{shlex.quote(str(SYSTEM_CARGO_REGISTRY_DIR))} "
        f"{shlex.quote(str(part_info.stage_dir / CARGO_REGISTRY_DIR))}; do" in joined
    )
    # ... by symlinking each package directory into it.
    assert f'ln -sfn -t {merged} "$pkg"' in joined


# ---------------------------------------------------------------------------
# Test step
# ---------------------------------------------------------------------------


@requires_rust
def test_build_commands_run_cargo_test(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(part_info)

    commands = plugin.get_build_commands()

    assert any(cmd.startswith("cargo test --release") for cmd in commands)


@requires_rust
def test_test_command_respects_features(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML + "[features]\nfoo = []\nbar = []\n",
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-features": ["foo", "bar"]},
    )

    commands = plugin.get_build_commands()

    test_cmd = next(c for c in commands if c.startswith("cargo test"))
    # features are passed as a single comma-separated --features flag
    assert "--features foo,bar" in test_cmd


@requires_rust
def test_test_command_respects_all_features(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-features": ["*"]},
    )

    commands = plugin.get_build_commands()

    test_cmd = next(c for c in commands if c.startswith("cargo test"))
    assert "--all-features" in test_cmd


# ---------------------------------------------------------------------------
# Library crates
# ---------------------------------------------------------------------------


@requires_rust
def test_library_crate_still_runs_tests(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        LIBRARY_CARGO_TOML,
        src_files={"src/lib.rs": "pub fn hi() {}\n"},
    )
    plugin = _make_plugin(part_info)

    commands = plugin.get_build_commands()

    assert any(cmd.startswith("cargo test --release") for cmd in commands)


# ---------------------------------------------------------------------------
# Auto-detection
# ---------------------------------------------------------------------------


@requires_rust
def test_invalid_cargo_toml_raises(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        "this is = = not valid toml [[[",
        src_files={"src/lib.rs": "pub fn hi() {}\n"},
    )
    plugin = _make_plugin(part_info)

    with pytest.raises(parts_errors.PartsError, match="Cannot parse Cargo.toml"):
        plugin.get_build_commands()


# ---------------------------------------------------------------------------
# Registry replacement configuration
# ---------------------------------------------------------------------------


def _config_toml(commands: list[str]) -> str:
    """Extract the config.toml payload from the ``echo`` build command."""
    echo_cmd = next(
        c for c in commands if c.startswith("echo ") and c.endswith("config.toml")
    )
    return shlex.split(echo_cmd)[1]


@requires_rust
def test_config_toml_content(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(part_info)

    config = tomlkit.parse(_config_toml(plugin.get_build_commands()))

    # The generated configuration only replaces crates-io with the
    # part's merged registry.  Binaries install under /usr (FHS) via
    # CARGO_INSTALL_ROOT, not via this file.
    assert config == {
        "source": {
            "local": {"directory": str(_merged_registry(part_info))},
            "crates-io": {"replace-with": "local"},
        },
    }


@requires_rust
def test_build_commands_generate_lockfile(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(part_info)

    commands = plugin.get_build_commands()

    manifest = shlex.quote(str(part_info.part_build_subdir / "Cargo.toml"))
    assert f"cargo generate-lockfile --manifest-path {manifest}" in commands


# ---------------------------------------------------------------------------
# Binary installation
# ---------------------------------------------------------------------------


@requires_rust
def test_binary_crate_installed_from_packaged_registry_copy(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(part_info)

    commands = plugin.get_build_commands()

    assert _install_commands(commands) == [
        _expected_install_cmd(part_info, "my-bin", "1.2.3")
    ]


@requires_rust
def test_binary_crate_install_only_selected_bins(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={
            "src/main.rs": "fn main() {}\n",
            "src/bin/my-bin2.rs": "fn main() {}\n",
        },
    )
    plugin = _make_plugin(part_info, {"cargo-bins": ["my-bin2"]})

    commands = plugin.get_build_commands()

    assert _install_commands(commands) == [
        _expected_install_cmd(part_info, "my-bin", "1.2.3", bins=["my-bin2"])
    ]


@requires_rust
def test_binary_crate_install_select_no_bins(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={
            "src/main.rs": "fn main() {}\n",
            "src/bin/my-bin2.rs": "fn main() {}\n",
        },
    )
    plugin = _make_plugin(part_info, {"cargo-bins": []})

    commands = plugin.get_build_commands()

    assert _install_commands(commands) == []


@requires_rust
def test_library_crate_not_installed(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        LIBRARY_CARGO_TOML,
        src_files={"src/lib.rs": "pub fn hi() {}\n"},
    )
    plugin = _make_plugin(part_info)

    assert _install_commands(plugin.get_build_commands()) == []


# ---------------------------------------------------------------------------
# Packaging and registry publication
# ---------------------------------------------------------------------------


@requires_rust
def test_packaged_crates_published_to_registry(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        LIBRARY_CARGO_TOML,
        src_files={"src/lib.rs": "pub fn hi() {}\n"},
    )
    plugin = _make_plugin(part_info)

    commands = plugin.get_build_commands()

    out_registry = shlex.quote(str(part_info.part_install_dir / CARGO_REGISTRY_DIR))
    merged = shlex.quote(str(_merged_registry(part_info)))
    joined = "\n".join(commands)
    assert f"mkdir -p {out_registry}" in commands
    # each packaged crate in cargo's package output directory ...
    assert 'for crate in "$CARGO_TARGET_DIR"/package/*.crate; do' in commands
    # ... is unpacked into the part's registry (shipped in the artifact) ...
    assert f'    tar xzf "$crate" -C {out_registry} --one-top-level="$name"' in joined
    # ... marked with a checksum stub so it forms a valid directory source ...
    assert (
        f'    echo \'{{"files":{{}}}}\' >{out_registry}/"$name"/.cargo-checksum.json'
        in joined
    )
    # ... and linked into the merged registry so dependency resolution
    # (notably during cargo install) sees the packaged copy.
    assert f'    ln -sfn -t {merged} {out_registry}/"$name"' in joined


# ---------------------------------------------------------------------------
# Workspaces
# ---------------------------------------------------------------------------


@requires_rust
def test_workspace_installs_every_binary_member(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_workspace(
        part_info,
        '[workspace]\nmembers = ["bin-a", "bin-c"]\n',
        bin_members=["bin-a", "bin-c"],
    )
    plugin = _make_plugin(part_info)

    assert _install_commands(plugin.get_build_commands()) == [
        _expected_install_cmd(part_info, "bin-a", "1.2.3"),
        _expected_install_cmd(part_info, "bin-c", "1.2.3"),
    ]


@requires_rust
def test_workspace_skips_library_members(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_workspace(
        part_info,
        '[workspace]\nmembers = ["bin-a", "lib-b"]\n',
        bin_members=["bin-a"],
        lib_members=["lib-b"],
    )
    plugin = _make_plugin(part_info)

    install_cmds = _install_commands(plugin.get_build_commands())

    # only the member with a binary target is installed
    assert install_cmds == [_expected_install_cmd(part_info, "bin-a", "1.2.3")]


@requires_rust
def test_workspace_default_members_selects_binaries(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_workspace(
        part_info,
        WORKSPACE_DEFAULT_MEMBERS_CARGO_TOML,
        bin_members=["bin-a"],
        lib_members=["lib-b"],
    )
    plugin = _make_plugin(part_info)

    install_cmds = _install_commands(plugin.get_build_commands())

    assert install_cmds == [_expected_install_cmd(part_info, "bin-a", "1.2.3")]


# ---------------------------------------------------------------------------
# Package and feature selection
# ---------------------------------------------------------------------------


@requires_rust
def test_packages_wildcard_selects_entire_workspace(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_workspace(
        part_info,
        WORKSPACE_CARGO_TOML,
        bin_members=["crate-a", "crate-b"],
    )
    plugin = _make_plugin(part_info, {"source": ".", "cargo-packages": ["*"]})

    commands = plugin.get_build_commands()

    test_cmd = next(c for c in commands if c.startswith("cargo test"))
    package_cmd = next(c for c in commands if c.startswith("cargo package"))
    assert "--workspace" in test_cmd
    assert "--workspace" in package_cmd


@requires_rust
def test_specific_package_flags_and_install(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_workspace(
        part_info,
        WORKSPACE_CARGO_TOML,
        bin_members=["crate-a", "crate-b"],
    )
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-packages": ["crate-a"]},
    )

    commands = plugin.get_build_commands()

    test_cmd = next(c for c in commands if c.startswith("cargo test"))
    package_cmd = next(c for c in commands if c.startswith("cargo package"))
    assert "--package crate-a" in test_cmd
    assert "--package crate-a" in package_cmd
    assert _install_commands(commands) == [
        _expected_install_cmd(part_info, "crate-a", "1.2.3")
    ]


@requires_rust
def test_specific_library_package_not_installed(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_workspace(
        part_info,
        WORKSPACE_CARGO_TOML,
        bin_members=["crate-a"],
        lib_members=["crate-b"],
    )
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-packages": ["crate-b"]},
    )

    commands = plugin.get_build_commands()

    test_cmd = next(c for c in commands if c.startswith("cargo test"))
    assert "--package crate-b" in test_cmd
    assert _install_commands(commands) == []


@requires_rust
def test_unknown_package_name_raises(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_workspace(
        part_info,
        '[workspace]\nmembers = ["crate-a"]\n',
        bin_members=["crate-a"],
    )
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-packages": ["missing"]},
    )

    with pytest.raises(ValueError, match="package `missing` not found"):
        plugin.get_build_commands()


@requires_rust
def test_packages_wildcard_with_others_raises(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    with pytest.raises(ValueError, match="wildcard package"):
        _make_plugin(
            part_info,
            {"source": ".", "cargo-packages": ["*", "other"]},
        )


def test_features_wildcard_with_others_raises(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    with pytest.raises(ValueError, match="wildcard feature"):
        _make_plugin(
            part_info,
            {"source": ".", "cargo-features": ["*", "other"]},
        )


@requires_rust
def test_no_default_features_flag_on_all_commands(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-no-default-features": True},
    )

    commands = plugin.get_build_commands()

    test_cmd = next(c for c in commands if c.startswith("cargo test"))
    package_cmd = next(c for c in commands if c.startswith("cargo package"))
    install_cmd = _install_commands(commands)[0]
    assert "--no-default-features" in test_cmd
    assert "--no-default-features" in package_cmd
    assert "--no-default-features" in install_cmd


@requires_rust
def test_feature_flags_on_package_command(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML + "[features]\nfoo = []\nbar = []\n",
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-features": ["foo", "bar"]},
    )

    commands = plugin.get_build_commands()

    package_cmd = next(c for c in commands if c.startswith("cargo package"))
    assert "--features foo,bar" in package_cmd


# ---------------------------------------------------------------------------
# Verification toggle
# ---------------------------------------------------------------------------


@requires_rust
def test_no_verify_skips_tests_and_disables_package_verification(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"src/main.rs": "fn main() {}\n"},
    )
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-no-verify": True},
    )

    commands = plugin.get_build_commands()

    assert not any(c.startswith("cargo test") for c in commands)
    package_cmd = next(c for c in commands if c.startswith("cargo package"))
    assert package_cmd.endswith("--no-verify")
    # lockfile generation and installation still happen
    assert any(c.startswith("cargo generate-lockfile") for c in commands)
    assert _install_commands(commands)


# ---------------------------------------------------------------------------
# Manifest path
# ---------------------------------------------------------------------------


@requires_rust
def test_custom_manifest_path(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_crate(
        part_info,
        BINARY_CARGO_TOML,
        src_files={"sub/src/main.rs": "fn main() {}\n"},
    )
    # move the manifest into the subdirectory
    build_dir = part_info.part_build_subdir
    (build_dir / "Cargo.toml").rename(build_dir / "sub" / "Cargo.toml")
    plugin = _make_plugin(
        part_info,
        {"source": ".", "cargo-manifest-path": "sub/Cargo.toml"},
    )

    commands = plugin.get_build_commands()

    manifest = shlex.quote(str(build_dir / "sub" / "Cargo.toml"))
    for prefix in ("cargo generate-lockfile", "cargo test", "cargo package"):
        cmd = next(c for c in commands if c.startswith(prefix))
        assert f"--manifest-path {manifest}" in cmd


# ---------------------------------------------------------------------------
# Shell escaping
# ---------------------------------------------------------------------------


@requires_rust
def test_commands_survive_paths_with_shell_metacharacters(tmp_path, monkeypatch):
    """Generated commands are safely escaped for hostile paths.

    Every directory the plugin interpolates derives from the working
    directory, so generate the commands from a directory whose name
    contains an apostrophe and a space, with a ``cargo-manifest-path``
    containing an apostrophe. Improperly escaped commands would either
    split words or let the metacharacters alter the generated shell.
    """
    build_root = tmp_path / "crystal's workspace"
    build_root.mkdir()
    monkeypatch.chdir(build_root)

    part_info = _make_part_info(build_root)
    build_dir = part_info.part_build_subdir
    # the derived directories really do contain the metacharacters
    assert "crystal's workspace" in str(build_dir)
    assert "crystal's workspace" in str(part_info.part_install_dir)
    assert "crystal's workspace" in str(part_info.part_cache_dir)

    manifest_dir = build_dir / "it's"
    manifest_dir.mkdir(parents=True)
    (manifest_dir / "Cargo.toml").write_text(BINARY_CARGO_TOML)
    (manifest_dir / "src").mkdir()
    (manifest_dir / "src" / "main.rs").write_text("fn main() {}\n")

    plugin = _make_plugin(
        part_info, {"source": ".", "cargo-manifest-path": "it's/Cargo.toml"}
    )
    commands = plugin.get_build_commands()

    # the full script is syntactically valid shell
    subprocess.run(["bash", "-n", "-c", "\n".join(commands)], check=True)

    # A stub cargo records its arguments: executing each cargo command
    # through a real shell must pass exactly the words the command
    # parses into, apostrophes and spaces included.
    stub_bin = tmp_path / "stub-bin"
    stub_bin.mkdir()
    argv_file = tmp_path / "argv"
    (stub_bin / "cargo").write_text(
        f"#!/bin/sh\nprintf '%s\\n' \"$@\" > {shlex.quote(str(argv_file))}\n"
    )
    (stub_bin / "cargo").chmod(0o755)
    monkeypatch.setenv("PATH", f"{stub_bin}{os.pathsep}{os.environ['PATH']}")

    cargo_commands = [c for c in commands if c.startswith("cargo ")]
    assert cargo_commands
    for cmd in cargo_commands:
        subprocess.run(["bash", "-c", cmd], check=True)
        assert argv_file.read_text().splitlines() == shlex.split(cmd)[1:]


# ---------------------------------------------------------------------------
# Environment validator
# ---------------------------------------------------------------------------


class _RecordingValidator(CargoPluginEnvironmentValidator):
    """Validator that records executed commands and simulates failures.

    Commands listed in ``fail_commands`` simulate a missing tool (exit
    code 127); all others succeed.
    """

    def __init__(
        self,
        properties: CargoPluginProperties,
        recorded: list[str],
        fail_commands: tuple[str, ...],
    ) -> None:
        super().__init__(part_name="my-part", env="", properties=properties)
        self._recorded = recorded
        self._fail_commands = fail_commands

    def _execute(self, cmd: str) -> str:
        self._recorded.append(cmd)
        if cmd in self._fail_commands:
            raise subprocess.CalledProcessError(127, cmd)
        return "1.2.3 test"


def _make_validator(properties=None, recorded=None, fail_commands=()):
    """Create a validator that records commands and simulates missing tools.

    Commands are recorded into ``recorded`` (created if not given).
    Commands listed in ``fail_commands`` simulate a missing tool
    (exit code 127); others succeed.
    """
    props = CargoPluginProperties.unmarshal(properties or {"source": "."})
    return _RecordingValidator(
        properties=props,
        recorded=recorded if recorded is not None else [],
        fail_commands=fail_commands,
    )


def test_validator_checks_cargo_and_rustc():
    recorded: list[str] = []
    validator = _make_validator(recorded=recorded)

    validator.validate_environment()

    assert recorded == ["cargo --version", "rustc --version"]


def test_validator_missing_cargo_raises():
    validator = _make_validator(fail_commands=("cargo --version",))

    with pytest.raises(
        parts_errors.PluginEnvironmentValidationError, match="'cargo' not found"
    ):
        validator.validate_environment()


def test_validator_tolerates_missing_tools_with_deps_part():
    validator = _make_validator(fail_commands=("cargo --version",))

    # a part named "cargo-deps" may provide the toolchain later
    validator.validate_environment(part_dependencies=["cargo-deps"])
