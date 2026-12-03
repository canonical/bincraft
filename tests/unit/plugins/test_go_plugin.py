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

"""Unit tests for the Bincraft Go plugin."""

import sys
from pathlib import Path

import pytest
from bincraft.plugins import SliceContext
from bincraft.plugins.go.go_plugin import (
    _LDFLAGS,
    _SCRATCH,
    GOCODE_SRC,
    GoPlugin,
)
from bincraft.plugins.go.gomodproxy.modfile import ModFile, Requirement
from bincraft.plugins.go.gomodproxy.proxy import (
    ProxyEntry,
    ProxyPlan,
    _main,
    plan_proxy,
    write_proxy,
)
from bincraft.plugins.go.gomodproxy.zipselect import _is_vendored, lang_version
from craft_parts import Part, PartInfo, ProjectInfo


def _make_plugin(tmp_path, arch="amd64"):
    """Construct a GoPlugin for the given architecture."""
    part_info = PartInfo(
        project_info=ProjectInfo(
            application_name="test",
            cache_dir=tmp_path,
            arch=arch,
        ),
        part=Part("my-part", {}),
    )
    properties = GoPlugin.properties_class.unmarshal({"source": "."})
    return GoPlugin(properties=properties, part_info=part_info), part_info


_PROXY_MODULE = "bincraft.plugins.go.gomodproxy.proxy"


def _proxy_command(plugin):
    """Return the single command that builds the module proxy."""
    return next(cmd for cmd in plugin.get_build_commands() if _PROXY_MODULE in cmd)


def _tree_snapshot(root):
    """Map every file under ``root`` to its contents, for change detection."""
    return {
        path.relative_to(root): path.read_bytes()
        for path in sorted(Path(root).rglob("*"))
        if path.is_file()
    }


# ---------------------------------------------------------------------------
# Build environment
# ---------------------------------------------------------------------------


def test_build_environment_offline_toolchain(tmp_path):
    """GOTOOLCHAIN=local prevents any network fetch of a toolchain."""
    plugin, _ = _make_plugin(tmp_path)
    env = plugin.get_build_environment()
    assert env["GOTOOLCHAIN"] == "local"


def test_build_environment_gosumdb_off(tmp_path):
    """GOSUMDB=off: offline builds must not consult the checksum database."""
    plugin, _ = _make_plugin(tmp_path)
    env = plugin.get_build_environment()
    assert env["GOSUMDB"] == "off"


def test_build_environment_gowork_off(tmp_path):
    """GOWORK=off: a go.work above the module root must not bypass GOPROXY."""
    plugin, _ = _make_plugin(tmp_path)
    env = plugin.get_build_environment()
    assert env["GOWORK"] == "off"


def test_build_environment_gobin(tmp_path):
    """GOBIN points into usr/bin under the part install dir."""
    plugin, part_info = _make_plugin(tmp_path)
    env = plugin.get_build_environment()
    assert env["GOBIN"] == str(part_info.part_install_dir / "usr/bin")


def test_build_environment_go_dirs_inside_build_dir(tmp_path):
    """GOCACHE, GOMODCACHE, GOPATH, and GOTMPDIR all live inside the part build dir."""
    plugin, part_info = _make_plugin(tmp_path)
    env = plugin.get_build_environment()
    scratch = part_info.part_build_dir / _SCRATCH
    assert env["GOCACHE"] == str(scratch / "gocache")
    assert env["GOMODCACHE"] == str(scratch / "gomodcache")
    assert env["GOPATH"] == str(scratch / "gopath")
    assert env["GOTMPDIR"] == str(scratch / "gotmp")


# ---------------------------------------------------------------------------
# GOFLAGS
# ---------------------------------------------------------------------------


def test_goflags_trimpath_and_buildvcs(tmp_path):
    """GOFLAGS always contains -trimpath and -buildvcs=false."""
    plugin, _ = _make_plugin(tmp_path)
    goflags = plugin.get_build_environment()["GOFLAGS"].split()
    assert "-trimpath" in goflags
    assert "-buildvcs=false" in goflags


def test_goflags_mod_mod(tmp_path):
    """GOFLAGS carries -mod=mod.

    The build deletes go.sum, and the default -mod=readonly refuses to build
    with a missing go.sum entry instead of recording the hash of the source
    the proxy served.
    """
    plugin, _ = _make_plugin(tmp_path)
    assert "-mod=mod" in plugin.get_build_environment()["GOFLAGS"].split()


def test_ldflags_not_in_goflags(tmp_path):
    """The multi-word -ldflags value MUST NOT appear in GOFLAGS.

    GOFLAGS splits on whitespace and does not honour quoting; putting a
    quoted multi-word value there causes ``go`` to fail with "unknown flag".
    The ldflags therefore travel on the command line only.
    """
    plugin, _ = _make_plugin(tmp_path)
    goflags = plugin.get_build_environment()["GOFLAGS"]
    assert "-ldflags" not in goflags
    assert _LDFLAGS not in goflags


def test_build_commands_remove_gosum_before_install(tmp_path):
    """go.sum is deleted before go install runs.

    go.sum verification does not depend on GOSUMDB. A checksum recorded
    against an upstream download can never match an archive the proxy
    repacked from staged sources, so leaving go.sum in place fails the build
    with a checksum mismatch.
    """
    plugin, part_info = _make_plugin(tmp_path)
    commands = plugin.get_build_commands()

    gosum = part_info.part_build_subdir / "go.sum"
    rm_at = next(i for i, cmd in enumerate(commands) if cmd == f'rm -f "{gosum}"')
    install_at = next(
        i for i, cmd in enumerate(commands) if cmd.startswith("go install")
    )
    assert rm_at < install_at


# ---------------------------------------------------------------------------
# Build commands — install line
# ---------------------------------------------------------------------------


def test_build_commands_uses_go_install(tmp_path):
    """go install is used, never 'go build -o dir/ ./...'.

    ``go build -o dir/ ./...`` exits 1 with 'no main packages to build' on a
    library-only module; ``go install`` works for both libraries and binaries.
    The plugin does compile the helper with ``go build -o``, but that targets a
    single source file, never the module's ``./...``.
    """
    plugin, _ = _make_plugin(tmp_path)
    commands = plugin.get_build_commands()
    # The module itself must be built with go install, not go build -o ... ./...
    assert not any(cmd.startswith("go build") and "./..." in cmd for cmd in commands)
    install_cmds = [cmd for cmd in commands if cmd.startswith("go install")]
    assert len(install_cmds) == 1


def test_build_commands_install_ldflags(tmp_path):
    """The install line carries the exact ldflags on the command line."""
    plugin, _ = _make_plugin(tmp_path)
    install_line = next(
        cmd for cmd in plugin.get_build_commands() if cmd.startswith("go install")
    )
    assert f'-ldflags "{_LDFLAGS}"' in install_line


# ---------------------------------------------------------------------------
# Build commands — proxy
# ---------------------------------------------------------------------------


def test_build_environment_goproxy_file_url(tmp_path):
    """GOPROXY is set to a file:// URL ending in ,off."""
    plugin, part_info = _make_plugin(tmp_path)
    env = plugin.get_build_environment()
    scratch = part_info.part_build_dir / _SCRATCH
    assert env["GOPROXY"] == f"file://{scratch / 'proxy'},off"


def test_proxy_command_scan_roots_ordered(tmp_path):
    """The proxy scan roots are: part install, stage, each with GOCODE_SRC appended.

    Earlier roots must win, so a part's own staged slices take precedence
    over the shared stage; plan_proxy keeps the first module path it sees,
    so this depends on argument order.
    """
    plugin, part_info = _make_plugin(tmp_path)
    proxy_cmd = _proxy_command(plugin)

    require = part_info.part_build_subdir / "go.mod"
    out = part_info.part_build_dir / _SCRATCH / "proxy"
    install_root = part_info.part_install_dir / GOCODE_SRC
    stage_root = part_info.stage_dir / GOCODE_SRC

    assert f'--require "{require}"' in proxy_cmd
    assert f'--out "{out}"' in proxy_cmd
    assert f'--scan "{install_root}" "{stage_root}"' in proxy_cmd


def test_proxy_command_runs_before_go_install(tmp_path):
    """The proxy must exist on disk before the toolchain resolves GOPROXY."""
    plugin, _ = _make_plugin(tmp_path)
    commands = plugin.get_build_commands()

    proxy_at = next(i for i, cmd in enumerate(commands) if _PROXY_MODULE in cmd)
    install_at = next(
        i for i, cmd in enumerate(commands) if cmd.startswith("go install")
    )
    assert proxy_at < install_at


def test_get_build_commands_writes_nothing(tmp_path):
    """get_build_commands() may look at the build tree but must not touch it.

    The generated script has to reproduce the build step on its own, which it
    cannot do if the plugin quietly performs part of the work while the
    commands are being assembled.
    """
    plugin, part_info = _make_plugin(tmp_path)
    part_info.part_build_dir.mkdir(parents=True, exist_ok=True)
    before = _tree_snapshot(tmp_path)

    plugin.get_build_commands()

    assert _tree_snapshot(tmp_path) == before


def test_scratch_command_creates_every_cache_dir(tmp_path):
    """Go creates GOCACHE and GOMODCACHE on demand, but not GOTMPDIR."""
    plugin, part_info = _make_plugin(tmp_path)
    commands = plugin.get_build_commands()
    scratch = part_info.part_build_dir / _SCRATCH

    mkdir_cmd = next(cmd for cmd in commands if "gotmp" in cmd)
    for name in ("gocache", "gomodcache", "gopath", "gotmp"):
        assert f'"{scratch / name}"' in mkdir_cmd


# ---------------------------------------------------------------------------
# Build commands — export
# ---------------------------------------------------------------------------


def test_build_commands_export_destination(tmp_path):
    """The export command writes into <install>/usr/share/gocode/src."""
    plugin, part_info = _make_plugin(tmp_path)
    commands = plugin.get_build_commands()
    export_cmd = next(
        cmd for cmd in commands if "bincraft.plugins.go.gomodproxy.export" in cmd
    )
    expected_to = str(part_info.part_install_dir / GOCODE_SRC)
    assert f'. "{expected_to}"' in export_cmd


def test_build_commands_export_excludes_scratch_dir(tmp_path):
    """The export command excludes the .bincraft scratch dir.

    Without this exclusion the plugin's own scratch would land in the module
    payload and change its checksum.
    """
    plugin, part_info = _make_plugin(tmp_path)
    commands = plugin.get_build_commands()
    scratch = part_info.part_build_dir / _SCRATCH
    export_cmd = next(
        cmd for cmd in commands if "bincraft.plugins.go.gomodproxy.export" in cmd
    )
    assert export_cmd.endswith(f'"{scratch}"')


def test_helper_vendor_rules():
    """The helper's vendor exclusions match golang.org/x/mod/zip, version gate included.

    A module's h1 is computed over the file set, so selecting one file
    differently from the toolchain changes the hash and breaks every consumer's
    go.sum. The expectations were verified against x/mod/zip.CreateFromDir.
    """
    cases = [
        ("cmd/main.go", "go1.24", False),
        ("vendor/modules.txt", "", False),
        ("vendor/modules.txt", "go1.21", False),
        ("vendor/modules.txt", "go1.24", True),
        ("vendor/foo.go", "go1.21", False),
        ("vendor/foo/foo.go", "go1.21", True),
        ("vendor/foo/foo.go", "go1.24", True),
        ("pkg/vendor/vendor.go", "go1.21", True),
        ("pkg/vendor/vendor.go", "go1.24", False),
        ("a/b/vendor/x/y.go", "go1.21", True),
        ("a/b/vendor/x/y.go", "go1.24", True),
    ]
    for name, vers, want in cases:
        assert _is_vendored(name, vers) is want


def test_lang_version(tmp_path):
    cases = {
        "module m\n\ngo 1.24\n": "go1.24",
        "module m\n\ngo 1.25.3\n": "go1.25",
        "module m\n\ngo 1.21 // trailing\n": "go1.21",
        "module m\n": "",
    }
    for content, want in cases.items():
        d = tmp_path / f"case_{hash(content)}"
        d.mkdir()
        (d / "go.mod").write_text(content)
        assert lang_version(d) == want


# ---------------------------------------------------------------------------
# Build snaps / packages
# ---------------------------------------------------------------------------


def test_get_build_snaps_empty(tmp_path):
    """The plugin never declares build snaps; the toolchain is the user's business."""
    plugin, _ = _make_plugin(tmp_path)
    assert plugin.get_build_snaps() == set()


def test_get_build_packages_empty(tmp_path):
    """The plugin never declares build packages; the toolchain is the user's business."""
    plugin, _ = _make_plugin(tmp_path)
    assert plugin.get_build_packages() == set()


# ---------------------------------------------------------------------------
# Module proxy
# ---------------------------------------------------------------------------


def _write_module(directory, module_path):
    """Create a minimal module source tree at ``directory``."""
    directory.mkdir(parents=True, exist_ok=True)
    (directory / "go.mod").write_text(f"module {module_path}\n\ngo 1.22\n")
    (directory / "lib.go").write_text("package lib\n")
    return directory


def _patch_mod_parsing(mocker, requires=()):
    """Read go.mod without the go toolchain, so these tests run anywhere.

    Both discovery and proxy bind ``read_mod_file`` at import time, so each
    has to be patched separately. Only the main module's requirements are
    ever consulted, so returning them for every file is harmless.
    """

    def parse(path):
        module_path = next(
            (
                line.split(maxsplit=1)[1].strip()
                for line in Path(path).read_text().splitlines()
                if line.startswith("module ")
            ),
            "",
        )
        return ModFile(module_path=module_path, requires=requires)

    for name in ("discovery", "proxy"):
        mocker.patch(f"bincraft.plugins.go.gomodproxy.{name}.read_mod_file", parse)


def test_plan_proxy_prefers_earlier_roots_and_reports_missing(tmp_path, mocker):
    """The first root providing a module wins; unresolvable requires are reported."""
    _patch_mod_parsing(
        mocker,
        (
            Requirement(path="example.com/dep", version="v1.0.0"),
            Requirement(path="example.com/gone", version="v2.0.0"),
        ),
    )
    install = _write_module(tmp_path / "install" / "dep", "example.com/dep")
    _write_module(tmp_path / "stage" / "dep", "example.com/dep")
    app = _write_module(tmp_path / "app", "example.com/app")

    plan = plan_proxy(app / "go.mod", [tmp_path / "install", tmp_path / "stage"])

    assert plan.wired == (ProxyEntry("example.com/dep", "v1.0.0", install),)
    assert plan.missing == ("example.com/gone v2.0.0",)


def test_plan_proxy_writes_nothing(tmp_path, mocker):
    """Planning is a read-only operation."""
    _patch_mod_parsing(mocker, (Requirement(path="example.com/dep", version="v1.0.0"),))
    _write_module(tmp_path / "install" / "dep", "example.com/dep")
    app = _write_module(tmp_path / "app", "example.com/app")
    before = _tree_snapshot(tmp_path)

    plan_proxy(app / "go.mod", [tmp_path / "install"])

    assert _tree_snapshot(tmp_path) == before


def test_write_proxy_emits_full_module_layout(tmp_path, mocker):
    """Every wired module gets the .info, .mod, .zip and list files go expects."""
    _patch_mod_parsing(mocker)
    dep = _write_module(tmp_path / "install" / "dep", "example.com/dep")
    plan = ProxyPlan(wired=(ProxyEntry("example.com/dep", "v1.0.0", dep),), missing=())

    write_proxy(plan, tmp_path / "proxy")

    at = tmp_path / "proxy" / "example.com/dep" / "@v"
    assert sorted(p.name for p in at.iterdir()) == [
        "list",
        "v1.0.0.info",
        "v1.0.0.mod",
        "v1.0.0.zip",
    ]
    assert (at / "list").read_text() == "v1.0.0\n"
    assert (at / "v1.0.0.mod").read_bytes() == (dep / "go.mod").read_bytes()
    assert '"Version":"v1.0.0"' in (at / "v1.0.0.info").read_text()


def test_proxy_cli_names_every_missing_dependency(tmp_path, mocker, capsys):
    """A missing dependency fails the build step and names what is absent.

    This is the offline guarantee: the toolchain must never be asked to go
    looking for something that was not staged.
    """
    _patch_mod_parsing(
        mocker,
        (
            Requirement(path="example.com/gone", version="v2.0.0"),
            Requirement(path="example.com/absent", version="v3.1.0"),
        ),
    )
    app = _write_module(tmp_path / "app", "example.com/app")
    mocker.patch.object(
        sys,
        "argv",
        [
            "proxy",
            "--require",
            str(app / "go.mod"),
            "--out",
            str(tmp_path / "proxy"),
            "--scan",
            str(tmp_path / "install"),
        ],
    )

    assert _main() == 1

    err = capsys.readouterr().err
    assert "example.com/gone v2.0.0" in err
    assert "example.com/absent v3.1.0" in err
    assert not (tmp_path / "proxy").exists()


# ---------------------------------------------------------------------------
# Slice generation
# ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    ("primed_files", "is_multi_part", "expected_slices"),
    [
        pytest.param(set(), False, {}, id="empty"),
        pytest.param(
            {Path("usr/share/doc/other-pkg/copyright")},
            False,
            {},
            id="unrelated-files-do-not-generate-slices",
        ),
        pytest.param(
            {
                Path("usr/bin/tool-a"),
                Path("usr/bin/tool-b"),
                Path("usr/share/gocode/src/example.com/mod/go.mod"),
                Path("usr/share/gocode/src/example.com/mod/main.go"),
                Path("usr/share/doc/my-pkg/copyright"),
            },
            False,
            {
                "bins": {
                    "/usr/bin/tool-a": None,
                    "/usr/bin/tool-b": None,
                },
                "source": {
                    "/usr/share/gocode/src/example.com/mod/**": None,
                },
            },
            id="single-part",
        ),
        pytest.param(
            {
                Path("usr/bin/tool-a"),
                Path("usr/bin/tool-b"),
                Path("usr/share/gocode/src/example.com/mod/go.mod"),
                Path("usr/share/gocode/src/example.com/mod/main.go"),
                Path("usr/share/doc/my-pkg/copyright"),
            },
            True,
            {
                # part name is appended to the slice names for multi-part projects
                "bins-my-part": {
                    "/usr/bin/tool-a": None,
                    "/usr/bin/tool-b": None,
                },
                "source-my-part": {"/usr/share/gocode/src/example.com/mod/**": None},
            },
            id="multi-part",
        ),
    ],
)
def test_go_plugin_get_slices(
    primed_files: set[Path],
    is_multi_part: bool,
    expected_slices: dict[str, dict[str, None]],
) -> None:
    slices = GoPlugin.get_slices(
        primed_files,
        "my-part",
        is_multi_part=is_multi_part,
        context=SliceContext(project_name="my-bin", prime_dir=Path("prime")),
    )

    assert set(slices.keys()) == set(expected_slices.keys())
    for name, expected_contents in expected_slices.items():
        assert slices[name].contents == expected_contents
