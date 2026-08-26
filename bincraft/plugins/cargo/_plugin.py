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

"""The Bincraft Cargo plugin.

This plugin builds Rust crates for bincraft.  Unlike the upstream
craft-parts :class:`RustPlugin`, this is a standalone plugin whose build
workflow is tailored to bincraft's requirements (see FR-14160):

- ``cargo test --release`` is run to validate the crate.
- The crate is packaged with ``cargo package`` and the packaged copy is
  published to ``${CRAFT_PART_INSTALL}/usr/share/cargo/registry``, so it
  ships with the artifact and can be consumed as a vendored dependency by
  later parts and downstream builds.
- Binary crates are installed to ``${CRAFT_PART_INSTALL}/usr/bin``
  (Filesystem Hierarchy Standard compliant) with ``cargo install
  --no-track``, building from the packaged copy in the registry rather
  than from the local source tree.
- For a Cargo workspace, all members are tested and packaged, and every
  member with a binary target is installed.

Dependency crates are resolved from a merged directory source: a
part-local registry that combines the system registry at
``/usr/share/cargo/registry`` (populated by ``librust-*-dev`` build
packages), the registry staged by prerequisite parts, and this part's
own published crates.  Cargo is pointed at the merged source by a
registry replacement written to ``$CARGO_HOME/config.toml`` during the
build, so dependencies are resolved offline.

The plugin assumes a working Rust toolchain (``cargo`` and ``rustc``)
is already available in the build environment; it does not provision
or select one itself.
"""

from __future__ import annotations

import shlex
import subprocess
from collections.abc import Iterable
from functools import cached_property
from pathlib import Path
from typing import Literal

import cargo_metadata
import tomlkit
from cargo_metadata import Metadata as CargoMetadata
from cargo_metadata import Package as CargoPackage
from craft_parts import PartsError
from craft_parts.constraints import UniqueList
from craft_parts.plugins.base import Plugin
from craft_parts.plugins.properties import PluginProperties
from craft_parts.plugins.validator import PluginEnvironmentValidator
from overrides import override  # type: ignore[reportUnknownVariableType]
from pydantic import model_validator
from typing_extensions import Self

from ._constraints import CargoFeature, CargoIdent

# The system location where library crate sources are published so that
# other crates can resolve them as vendored dependencies.  On the build
# system this registry is populated by bincraft-level dependencies.
SYSTEM_CARGO_REGISTRY_DIR = Path("/usr/share/cargo/registry")

# The directory (relative to CRAFT_PART_INSTALL and CRAFT_STAGE) where
# library crate sources are published so they ship with the artifact and
# can be consumed as vendored dependencies by later parts.
CARGO_REGISTRY_DIR = Path("usr/share/cargo/registry")


class CargoPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the Bincraft Cargo plugin."""

    plugin: Literal["cargo"] = "cargo"

    cargo_manifest_path: Path = Path("Cargo.toml")
    cargo_features: UniqueList[CargoFeature | Literal["*"]] = []
    cargo_no_default_features: bool = False
    cargo_allow_dirty: bool = False
    cargo_no_verify: bool = False
    cargo_packages: UniqueList[CargoIdent | Literal["*"]] = []
    cargo_bins: UniqueList[CargoIdent | Literal["*"]] = ["*"]

    @model_validator(mode="after")
    def _validate_cargo_features(self) -> Self:
        if "*" in self.cargo_features and len(self.cargo_features) > 1:
            raise ValueError("wildcard feature `*` must be the only feature specified")
        return self

    @model_validator(mode="after")
    def _validate_cargo_packages(self) -> Self:
        if "*" in self.cargo_packages and len(self.cargo_packages) > 1:
            raise ValueError("wildcard package `*` must be the only package specified")
        return self

    @model_validator(mode="after")
    def _validate_cargo_bins(self) -> Self:
        if "*" in self.cargo_bins and len(self.cargo_bins) > 1:
            raise ValueError("wildcard bin `*` must be the only bin specified")
        return self


def _validate_cargo_features_in(
    props: CargoPluginProperties,
    packages: Iterable[CargoPackage],
) -> None:
    if "*" not in props.cargo_features:
        for feature_name in props.cargo_features:
            if not any(_feature_in_package(feature_name, pkg) for pkg in packages):
                raise ValueError(f"feature `{feature_name}` not found in the workspace")


def _validate_cargo_packages_in(
    props: CargoPluginProperties,
    package_names: Iterable[str],
) -> None:
    if "*" not in props.cargo_packages:
        for package_name in props.cargo_packages:
            if package_name not in package_names:
                raise ValueError(f"package `{package_name}` not found in the workspace")


def _validate_cargo_bins_in(
    props: CargoPluginProperties,
    packages: Iterable[CargoPackage],
) -> None:
    if "*" not in props.cargo_bins:
        target_names = {
            tgt.name for pkg in packages for tgt in pkg.targets if "bin" in tgt.kind
        }
        for bin_name in props.cargo_bins:
            if bin_name not in target_names:
                raise ValueError(f"bin `{bin_name}` not found in selected packages")


class CargoPluginEnvironmentValidator(PluginEnvironmentValidator):
    """Check the execution environment for the Cargo plugin.

    :param part_name: The part whose build environment is being validated.
    :param env: A string containing the build step environment setup.
    """

    _options: CargoPluginProperties

    @override
    def validate_environment(
        self, *, part_dependencies: list[str] | None = None
    ) -> None:
        """Ensure the environment has the dependencies to build Rust crates.

        :param part_dependencies: A list of the parts this part depends on.
        """
        for dependency in ("cargo", "rustc"):
            self.validate_dependency(
                dependency=dependency,
                plugin_name="cargo",
                part_dependencies=part_dependencies,
            )


class CargoPlugin(Plugin):
    """Rust Cargo plugin for bincraft.

    Builds Rust binary and library crates, running the crate's test suite
    first.  Binary crates are installed to ``/usr/bin``; library crates
    are published to the part's registry so they can be reused as
    vendored dependencies by later parts and downstream builds.

    This plugin uses the common plugin keys as well as those for "sources".
    For more information check the 'plugins' topic for the former and the
    'sources' topic for the latter.

    Additionally, this plugin uses the following plugin-specific keys:
        - cargo-manifest-path
          (string, default "Cargo.toml")
          The relative path of the workspace's Cargo.toml file.
          Equivalent to passing ``--manifest-path`` to cargo.

        - cargo-features
          (list of strings)
          Cargo features to activate.
          Features of workspace members may be enabled with ``package-name/feature-name`` syntax.
          Specify ["*"] for all features.

        - cargo-no-default-features
          (boolean, default False)
          Equivalent to passing ``--no-default-features`` to cargo.

        - cargo-allow-dirty
          (boolean, default False)
          Allow working directories with uncommitted VCS changes to be packaged.
          Equivalent to passing ``--allow-dirty`` to cargo.

        - cargo-no-verify
          (boolean, default False)
          Don't verify the package contents successfully build/test.
          Equivalent to passing ``--no-verify`` to cargo.

        - cargo-packages
          (list of strings)
          The Cargo packages to build and install.
          If left empty, uses Cargo's default package selection.
          Specify ["*"] for all packages in the workspace.

        - cargo-bins
          (list of strings, default ["*"])
          The Cargo binaries to install.
          A crate must be packaged to install its binaries.
          Specify [] to disable binary installation.
          Specify ["*"] for all binaries in the workspace.
    """

    properties_class = CargoPluginProperties
    validator_class = CargoPluginEnvironmentValidator
    _options: CargoPluginProperties

    # ------------------------------------------------------------------

    @cached_property
    def _workspace(self) -> CargoMetadata:
        """The cargo workspace for this part."""
        try:
            return cargo_metadata.run(manifest_path=self._manifest_path, no_deps=True)
        except FileNotFoundError as e:
            raise PartsError("Cannot run cargo metadata") from e
        except subprocess.CalledProcessError as e:
            raise PartsError("Cannot parse Cargo.toml") from e

    @cached_property
    def _workspace_packages(self) -> dict[str, CargoPackage]:
        """Return a dictionary of workspace packages keyed by their name."""
        return {p.name: p for p in self._workspace.workspace_packages()}

    @cached_property
    def _merged_registry_dir(self) -> Path:
        """The merged registry directory used for the part's dependency sources."""
        return self._part_info.part_cache_dir / "cargo/registry"

    @cached_property
    def _stage_registry_dir(self) -> Path:
        """The staged registry directory for the project."""
        return self._part_info.project_info.dirs.stage_dir / CARGO_REGISTRY_DIR

    @cached_property
    def _out_registry_dir(self) -> Path:
        """The output registry directory for the part."""
        return self._part_info.part_install_dir / CARGO_REGISTRY_DIR

    @cached_property
    def _out_install_root(self) -> Path:
        """The output install root for the part."""
        return self._part_info.part_install_dir / "usr"

    @cached_property
    def _cargo_home(self) -> Path:
        """The CARGO_HOME directory for the part."""
        return self._part_info.part_cache_dir / "cargo/home"

    @cached_property
    def _cargo_target_dir(self) -> Path:
        """The Cargo build target directory for the part."""
        return self._part_info.part_cache_dir / "cargo/target"

    @cached_property
    def _cargo_build_build_dir(self) -> Path:
        """The Cargo build build directory for the part."""
        # Don't include `{workspace-path-hash}` so install can reuse caches
        return self._part_info.part_cache_dir / "cargo/build"

    @cached_property
    def _manifest_path(self) -> Path:
        """The Cargo.toml manifest of the Cargo workspace."""
        return self._part_info.part_build_subdir / self._options.cargo_manifest_path

    @cached_property
    def _lockfile_path(self) -> Path:
        """The Cargo.lock lockfile of the Cargo workspace."""
        return self._manifest_path.parent / "Cargo.lock"

    # ------------------------------------------------------------------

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
        return {
            # $CARGO_BUILD_BUILD_DIR is a nice-to-have only;
            # cargo<1.91 will transparently ignore it (acceptable)
            "CARGO_BUILD_BUILD_DIR": str(self._cargo_build_build_dir),
            "CARGO_HOME": str(self._cargo_home),
            "CARGO_INCREMENTAL": "0",
            "CARGO_INSTALL_ROOT": str(self._out_install_root),
            "CARGO_NET_OFFLINE": "true",
            "CARGO_TARGET_DIR": str(self._cargo_target_dir),
        }

    @override
    def get_build_commands(self) -> list[str]:
        """Return a list of commands to run during the build step.

        The workflow sets up the registry used for dependency resolution
        and runs the test suite first, then:

        - publishes the crate sources to the cargo registry source, and
        - builds and installs binaries to ``/usr/bin``, if present.
        """
        # validate package-set first; feature-set and bin-set validation depend on it
        _validate_cargo_packages_in(self._options, self._workspace_packages)
        _validate_cargo_features_in(self._options, self._workspace_packages.values())
        _validate_cargo_bins_in(self._options, self._workspace_packages.values())

        commands = self._get_config_commands()

        # regenerate lock file --- use local registry versions
        manifest = shlex.quote(str(self._manifest_path))
        lockfile = shlex.quote(str(self._lockfile_path))
        commands += [f"rm -f {lockfile}"]
        commands += [f"cargo generate-lockfile --manifest-path {manifest}"]

        if not self._options.cargo_no_verify:
            commands += self._get_test_commands()
        commands += self._get_package_commands()
        commands += self._get_install_commands()

        return commands

    # ------------------------------------------------------------------

    def _get_config_commands(self) -> list[str]:
        """Return commands that configure Cargo.

        Configures the part-specific registry directory source and replaces the
        default crates.io registry source with it.
        """
        commands: list[str] = []

        if not self._options.cargo_allow_dirty:
            commands += [
                "# Ensure git status is clean",
                'test -z "$(git status --porcelain 2>/dev/null)"',
            ]

        commands += [
            "# Set up the registry replacement directory source",
            f"rm -rf {shlex.quote(str(self._merged_registry_dir))}",
            f"mkdir -p {shlex.quote(str(self._merged_registry_dir))}",
            (
                "for src in "
                f"{shlex.quote(str(SYSTEM_CARGO_REGISTRY_DIR))} "
                f"{shlex.quote(str(self._stage_registry_dir))}; do"
            ),
            '    [ -d "$src" ] || continue',
            '    for pkg in "$src"/*; do',
            '        [ -d "$pkg" ] || continue',
            f'        ln -sfn -t {shlex.quote(str(self._merged_registry_dir))} "$pkg"',
            "    done",
            "done",
        ]

        config = tomlkit.dumps(
            {
                "source": {
                    "local": {"directory": str(self._merged_registry_dir)},
                    "crates-io": {"replace-with": "local"},
                },
            }
        )
        commands += [
            "# Configure cargo to use the registry replacement directory source",
            'mkdir -p "$CARGO_HOME"',
            f'echo {shlex.quote(config)} > "$CARGO_HOME"/config.toml',
        ]

        return commands

    def _get_test_commands(self) -> list[str]:
        """Return commands that run the crate's test suite.

        The test command mirrors the same feature/parameter options used
        by the build so tests run under the same configuration.
        """
        cmd = " ".join(
            part
            for part in (
                "cargo test --release",
                self._get_feature_flags(),
                self._get_package_flags(),
            )
            if part
        )

        return ["# Run the test suite before packaging", cmd]

    def _get_package_commands(self) -> list[str]:
        """Return commands that package the crate and publish it.

        Each packaged crate is unpacked into the part's registry, which
        ships with the artifact, and linked into the merged registry so
        ``cargo install`` builds against the packaged copy of the crate
        and intra-workspace dependencies resolve.
        """
        commands: list[str] = []

        # YES, we deliberately allow `cargo package` to test building the package again,
        # even though we just tested it. This is because we test against the source tree
        # and `cargo package`'s verification step checks the crate after it's packaged.
        # The non-local crates' build work can be reused from the cache.

        commands += [
            "# Package the crate for the registry",
            'rm -rf "$CARGO_TARGET_DIR"/package',
            " ".join(
                part
                for part in (
                    "cargo package --allow-dirty",
                    self._get_feature_flags(),
                    self._get_package_flags(),
                    "--no-verify" if self._options.cargo_no_verify else "",
                )
                if part
            ),
        ]

        out_registry_dir = shlex.quote(str(self._out_registry_dir))
        part_registry_dir = shlex.quote(str(self._merged_registry_dir))
        commands += [
            "# Copy the packaged crate into the registry",
            f"mkdir -p {out_registry_dir}",
            'for crate in "$CARGO_TARGET_DIR"/package/*.crate; do',
            '    name="$(basename "$crate" .crate)"',
            f'    tar xzf "$crate" -C {out_registry_dir} --one-top-level="$name"',
            (
                "    echo '{\"files\":{}}'"
                f' >{out_registry_dir}/"$name"/.cargo-checksum.json'
            ),
            (f'    ln -sfn -t {part_registry_dir} {out_registry_dir}/"$name"'),
            "done",
        ]

        return commands

    def _get_install_commands(self) -> list[str]:
        """Return commands that install the crate.

        Binaries are installed from the packaged copy of the crate in
        the registry, and not from the local source tree.  Installing by
        name from the registry is deliberately avoided: ``cargo install
        <name>`` fails to download packages without dependencies when
        ``crates-io`` is replaced by a directory source (cargo >= 1.96),
        so the packaged copy is selected with ``--path`` instead.
        Ref: <https://github.com/rust-lang/cargo/issues/17458>
        """
        workspace_packages = {p.name: p for p in self._workspace.workspace_packages()}

        candidates: list[CargoPackage] = []
        if self._should_package_all:
            candidates += workspace_packages.values()
        elif self._options.cargo_packages:
            for name in self._options.cargo_packages:
                if name not in workspace_packages:
                    raise ValueError(f"Package '{name}' not found in the workspace")
                candidates += [workspace_packages[name]]
        else:
            candidates += self._workspace.workspace_default_packages()

        commands = ["# Install the packages with binary crates"]
        for p in candidates:
            bins = [t for t in p.targets if "bin" in t.kind]
            to_install = [t.name for t in bins if self._should_install_target(t)]
            if not to_install:
                continue

            path = self._out_registry_dir / f"{p.name}-{p.version}"
            path_flag = f"--path {shlex.quote(str(path))}"
            feature_flags = self._get_feature_flags(package=p)
            bin_flags = (
                "--bins"
                if len(bins) == len(to_install)
                else shlex.join(f"--bin={name}" for name in to_install)
            )

            commands.append(
                f"cargo install {p.name}@{p.version} --locked --no-track "
                f"{path_flag} {bin_flags} {feature_flags}".rstrip()
            )

        return commands

    # ------------------------------------------------------------------

    def _get_selected_packages(self) -> list[CargoPackage]:

        if self._should_package_all:
            return self._workspace.workspace_packages()

        if self._options.cargo_packages:
            workspace_packages = {
                p.name: p for p in self._workspace.workspace_packages()
            }
            selected: list[CargoPackage] = []
            for name in self._options.cargo_packages:
                if name not in workspace_packages:
                    raise ValueError(f"package '{name}' not found in the workspace")
                selected.append(workspace_packages[name])
            return selected

        return self._workspace.workspace_default_packages()

    def _get_feature_flags(self, *, package: CargoPackage | None = None) -> str:
        cmd = ""

        if self._options.cargo_no_default_features:
            cmd += "--no-default-features "

        if self._should_all_features:
            cmd += "--all-features"
        else:
            features = [
                f
                for f in self._options.cargo_features
                # Cargo helpfully errors if you request a non-existent feature.
                # Thus when installing packages we filter to only features which
                # exist in the package we're installing. Actually non-existent
                # features would have been caught earlier during packaging. This
                # filtering is intuitive enough that it should be fine to refine
                # Cargo's behavior here.
                if package is None or "/" not in f or _feature_in_package(f, package)
            ]
            if features:
                cmd += f"--features {shlex.quote(','.join(features))}"

        return cmd.rstrip()

    def _get_package_flags(self) -> str:
        cmd = f"--manifest-path {shlex.quote(str(self._manifest_path))}"

        if self._should_package_all:
            cmd += " --workspace"
        else:
            for package in self._options.cargo_packages:
                cmd += f" --package {shlex.quote(package)}"

        return cmd

    @cached_property
    def _should_all_features(self) -> bool:
        """Tests for ``cargo-features: ["*"]``."""
        return "*" in self._options.cargo_features

    @cached_property
    def _should_package_all(self) -> bool:
        """Tests for ``cargo-packages: ["*"]``."""
        return "*" in self._options.cargo_packages

    @cached_property
    def _should_install_all(self) -> bool:
        """Tests for ``cargo-bins: ["*"]``."""
        return "*" in self._options.cargo_bins

    def _should_install_target(self, target: cargo_metadata.Target) -> bool:
        """Determine if the given target should be installed."""
        return "bin" in target.kind and (
            self._should_install_all or target.name in self._options.cargo_bins
        )


def _feature_in_package(feature: str, package: cargo_metadata.Package) -> bool:
    """Check if the specified package contains the given feature."""
    return (
        feature in package.features
        or feature.startswith(f"{package.name}/")
        or any(feature.startswith(f"{dep.name}/") for dep in package.dependencies)
    )
