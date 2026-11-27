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

"""Integration tests for the Bincraft Ruby plugin."""

import os
import shutil
import subprocess
from pathlib import Path

import craft_parts
import pytest
from bincraft.plugins.ruby_plugin import GEM_PREFIX, RubyPlugin
from craft_parts import LifecycleManager, Step, errors

DATA_DIR = Path(__file__).parent / "test_ruby_plugin"
GEMS = GEM_PREFIX.lstrip("/")

pytestmark = pytest.mark.skipif(
    shutil.which("ruby") is None or shutil.which("gem") is None,
    reason="ruby and gem are required to build gems",
)


@pytest.fixture(autouse=True)
def _setup(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    # the host's own gem settings must not leak into the build
    monkeypatch.delenv("GEM_HOME", raising=False)
    monkeypatch.delenv("GEM_PATH", raising=False)
    craft_parts.plugins.register({"ruby": RubyPlugin})


def _source(tmp_path, name: str) -> Path:
    source = tmp_path / "src" / name
    shutil.copytree(DATA_DIR / name, source)
    return source


def _lifecycle(tmp_path, parts: dict) -> LifecycleManager:
    return LifecycleManager(
        {"parts": parts},
        application_name="bincraft",
        cache_dir=tmp_path / "cache",
        work_dir=tmp_path,
    )


def _prime(lf: LifecycleManager, stderr=None) -> None:
    with lf.action_executor() as ctx:
        ctx.execute(lf.plan(Step.PRIME), stderr=stderr)


def _prime_fails(tmp_path, source: Path) -> str:
    lf = _lifecycle(tmp_path, {"gem": {"plugin": "ruby", "source": str(source)}})
    log = tmp_path / "stderr.log"
    with log.open("w") as stderr, pytest.raises(errors.PluginBuildError):
        _prime(lf, stderr=stderr)
    return log.read_text()


def test_library_gem(tmp_path):
    lf = _lifecycle(
        tmp_path,
        {"lib": {"plugin": "ruby", "source": str(_source(tmp_path, "greeter_dep"))}},
    )
    _prime(lf)

    prime = lf.project_info.prime_dir
    gems = prime / GEMS
    assert (gems / "gems/greeter_dep-1.0.0/lib/greeter_dep.rb").read_text() == (
        DATA_DIR / "greeter_dep/lib/greeter_dep.rb"
    ).read_text()
    # no gem archive copy or other RubyGems bookkeeping
    assert sorted(p.name for p in gems.iterdir()) == ["gems", "specifications"]
    # executables are not allowed under /usr/share (UNI201)
    assert not [p for p in gems.rglob("*") if p.is_file() and p.stat().st_mode & 0o111]


def test_dependency_from_stage(tmp_path):
    lf = _lifecycle(
        tmp_path,
        {
            "lib": {
                "plugin": "ruby",
                "source": str(_source(tmp_path, "greeter_dep")),
                "prime": ["-*"],
            },
            "app": {
                "plugin": "ruby",
                "source": str(_source(tmp_path, "greeter")),
                "after": ["lib"],
            },
        },
    )
    _prime(lf)

    prime = lf.project_info.prime_dir
    # the dependency resolves from the stage area and is not bundled
    assert not list(prime.rglob("greeter_dep*"))
    stub = prime / "usr/bin/greet"
    assert stub.read_text().startswith("#!/usr/bin/ruby\n")
    gem_path = f"{prime / GEMS}:{lf.project_info.stage_dir / GEMS}"
    run = subprocess.run(
        [stub],
        env={**os.environ, "GEM_PATH": gem_path},
        capture_output=True,
        text=True,
        check=True,
    )
    assert run.stdout == "hello from greeter via greeter_dep\n"


def test_missing_dependency_fails(tmp_path):
    assert "greeter_dep" in _prime_fails(tmp_path, _source(tmp_path, "greeter"))


def test_no_gemspec_fails(tmp_path):
    source = _source(tmp_path, "greeter_dep")
    (source / "greeter_dep.gemspec").unlink()

    assert "expected exactly one gemspec" in _prime_fails(tmp_path, source)


def test_two_gemspecs_fail(tmp_path):
    source = _source(tmp_path, "greeter_dep")
    shutil.copy(source / "greeter_dep.gemspec", source / "other.gemspec")

    assert "expected exactly one gemspec" in _prime_fails(tmp_path, source)


@pytest.mark.skipif(shutil.which("make") is None, reason="requires make")
def test_native_extension_fails(tmp_path):
    stderr = _prime_fails(tmp_path, _source(tmp_path, "native"))

    assert "native extensions are not supported" in stderr
