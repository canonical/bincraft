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

"""Integration tests for the Bincraft Ruby plugin.

These tests execute the plugin's generated build commands against a real
Ruby toolchain, verifying the installed layout, the bin stubs, and
dependency resolution from the stage area end to end.
"""

import os
import shutil
import subprocess
import textwrap

import pytest
from bincraft.plugins.ruby_plugin import GEM_PREFIX, RubyPlugin
from craft_parts import Part, PartInfo, ProjectInfo

requires_ruby = pytest.mark.skipif(
    shutil.which("ruby") is None or shutil.which("gem") is None,
    reason="ruby and gem are required to execute build commands",
)

LIB_GEMSPEC = textwrap.dedent(
    """\
    Gem::Specification.new do |s|
      s.name = "greeter_dep"
      s.version = "1.0.0"
      s.summary = "Runtime dependency for the ruby plugin test gem"
      s.authors = ["Canonical Ltd."]
      s.license = "Apache-2.0"
      s.files = Dir["lib/**/*.rb"]
    end
    """
)

LIB_SOURCE = textwrap.dedent(
    """\
    module GreeterDep
      def self.greeting
        "hello from greeter via greeter_dep"
      end
    end
    """
)

APP_GEMSPEC = textwrap.dedent(
    """\
    Gem::Specification.new do |s|
      s.name = "greeter"
      s.version = "1.0.0"
      s.summary = "Test gem for the ruby plugin"
      s.authors = ["Canonical Ltd."]
      s.license = "Apache-2.0"
      s.files = Dir["lib/**/*.rb", "exe/*"]
      s.bindir = "exe"
      s.executables = ["greet"]
      s.add_dependency "greeter_dep", "~> 1.0"
    end
    """
)

APP_EXE = textwrap.dedent(
    """\
    #!/usr/bin/env ruby
    require "greeter_dep"
    puts GreeterDep.greeting
    """
)

# A gemspec with a native extension whose extconf writes a do-nothing
# Makefile, so the build runs without a compiler or Ruby headers.
EXT_GEMSPEC = textwrap.dedent(
    """\
    Gem::Specification.new do |s|
      s.name = "native"
      s.version = "1.0.0"
      s.summary = "Test gem with a native extension"
      s.authors = ["Canonical Ltd."]
      s.license = "Apache-2.0"
      s.files = Dir["lib/**/*.rb", "ext/**/*"]
      s.extensions = ["ext/native/extconf.rb"]
    end
    """
)

EXT_EXTCONF = 'File.write("Makefile", "all:\\n\\t@true\\ninstall:\\n\\t@true\\nclean:\\n\\t@true\\n")\n'


@pytest.fixture(autouse=True)
def _isolate_cwd(tmp_path, monkeypatch):
    """Run each test in its own directory.

    ``PartInfo`` derives its part directories from the current working
    directory, so isolating the cwd keeps the build/install dirs of each
    test separate and avoids cross-test contamination.
    """
    monkeypatch.chdir(tmp_path)


def _make_part_info(tmp_path, part_name: str = "my-part") -> PartInfo:
    cache_dir = tmp_path / "cache"
    cache_dir.mkdir(exist_ok=True)
    return PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=cache_dir),
        part=Part(part_name, {}),
    )


def _make_plugin(part_info) -> RubyPlugin:
    props = RubyPlugin.properties_class.unmarshal({"source": "."})
    return RubyPlugin(properties=props, part_info=part_info)


def _write_gem(part_info, files: dict[str, str]) -> None:
    """Write gem sources into the part's build directory."""
    build_dir = part_info.part_build_subdir
    build_dir.mkdir(parents=True, exist_ok=True)
    for rel_path, content in files.items():
        target = build_dir / rel_path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)


def _run_build_commands(part_info, plugin) -> subprocess.CompletedProcess[str]:
    """Execute the plugin's build commands the way craft-parts does.

    The build environment is exported inside the script so that the
    ``${CRAFT_*}`` references and command substitutions it contains are
    expanded by the shell, as they are in a real build.
    """
    for directory in (
        part_info.part_build_dir,
        part_info.part_install_dir,
        part_info.stage_dir,
    ):
        directory.mkdir(parents=True, exist_ok=True)
    exports = [
        f'export {key}="{value}"'
        for key, value in plugin.get_build_environment().items()
    ]
    script = "\n".join([*exports, *plugin.get_build_commands()])
    env = {
        **os.environ,
        "CRAFT_PART_BUILD": str(part_info.part_build_dir),
        "CRAFT_PART_INSTALL": str(part_info.part_install_dir),
        "CRAFT_STAGE": str(part_info.stage_dir),
    }
    # the distribution's gem directories must still be visible, but nothing
    # from the test host's own GEM_* settings may leak in
    env.pop("GEM_HOME", None)
    env.pop("GEM_PATH", None)
    return subprocess.run(
        ["bash", "-euo", "pipefail", "-c", script],
        cwd=part_info.part_build_subdir,
        env=env,
        capture_output=True,
        text=True,
        timeout=600,
        check=False,
    )


def _stage(part_info) -> None:
    """Copy the part's install tree into the stage area."""
    shutil.copytree(part_info.part_install_dir, part_info.stage_dir, dirs_exist_ok=True)


@requires_ruby
def test_end_to_end_library_gem(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_gem(
        part_info,
        {"greeter_dep.gemspec": LIB_GEMSPEC, "lib/greeter_dep.rb": LIB_SOURCE},
    )

    proc = _run_build_commands(part_info, _make_plugin(part_info))

    assert proc.returncode == 0, f"build failed:\n{proc.stdout}\n{proc.stderr}"
    install = part_info.part_install_dir
    prefix = install / GEM_PREFIX.lstrip("/")
    # Debian's gem layout: sources under gems/, a generated gemspec under
    # specifications/
    assert (prefix / "gems/greeter_dep-1.0.0/lib/greeter_dep.rb").read_text() == (
        LIB_SOURCE
    )
    assert (prefix / "specifications/greeter_dep-1.0.0.gemspec").is_file()
    # no gem archive copy, no empty bookkeeping directories, no build leftovers
    assert sorted(p.name for p in prefix.iterdir()) == ["gems", "specifications"]
    assert not list(part_info.part_build_dir.glob("*.gem"))
    # a library declares no executables, so there is no /usr/bin
    assert not (install / "usr/bin").exists()
    # nothing under /usr/share is executable (UNI201)
    assert not [
        p for p in prefix.rglob("*") if p.is_file() and p.stat().st_mode & 0o111
    ]


@requires_ruby
def test_end_to_end_dependency_chain(tmp_path):
    # part 1: the library gem is built and staged
    lib_info = _make_part_info(tmp_path, part_name="lib-part")
    _write_gem(
        lib_info,
        {"greeter_dep.gemspec": LIB_GEMSPEC, "lib/greeter_dep.rb": LIB_SOURCE},
    )
    proc = _run_build_commands(lib_info, _make_plugin(lib_info))
    assert proc.returncode == 0, f"build failed:\n{proc.stdout}\n{proc.stderr}"
    _stage(lib_info)

    # part 2: the application gem resolves the library from the stage area
    app_info = _make_part_info(tmp_path, part_name="app-part")
    _write_gem(app_info, {"greeter.gemspec": APP_GEMSPEC, "exe/greet": APP_EXE})
    proc = _run_build_commands(app_info, _make_plugin(app_info))
    assert proc.returncode == 0, f"build failed:\n{proc.stdout}\n{proc.stderr}"

    install = app_info.part_install_dir
    prefix = install / GEM_PREFIX.lstrip("/")
    # the dependency is resolved, not vendored into this part
    assert (prefix / "gems/greeter-1.0.0").is_dir()
    assert not (prefix / "gems/greeter_dep-1.0.0").exists()
    # the gemspec executable becomes a RubyGems stub in /usr/bin with a
    # stable interpreter path
    stub = install / "usr/bin/greet"
    assert stub.is_file()
    assert stub.stat().st_mode & 0o111
    assert stub.read_text().startswith("#!/usr/bin/ruby\n")
    # the stub runs with both gems visible at their layout paths
    gem_path = ":".join(
        str(d / GEM_PREFIX.lstrip("/")) for d in (install, app_info.stage_dir)
    )
    run = subprocess.run(
        [stub],
        env={**os.environ, "GEM_PATH": gem_path},
        capture_output=True,
        text=True,
        check=True,
    )
    assert run.stdout == "hello from greeter via greeter_dep\n"


@requires_ruby
def test_missing_dependency_fails(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_gem(part_info, {"greeter.gemspec": APP_GEMSPEC, "exe/greet": APP_EXE})

    proc = _run_build_commands(part_info, _make_plugin(part_info))

    assert proc.returncode != 0
    assert "greeter_dep" in proc.stderr
    assert not (part_info.part_install_dir / "usr/bin").exists()


@requires_ruby
@pytest.mark.parametrize(
    "files",
    [
        pytest.param({"lib/greeter_dep.rb": LIB_SOURCE}, id="none"),
        pytest.param(
            {
                "a.gemspec": LIB_GEMSPEC,
                "b.gemspec": LIB_GEMSPEC,
                "lib/greeter_dep.rb": LIB_SOURCE,
            },
            id="two",
        ),
    ],
)
def test_wrong_gemspec_count_fails(tmp_path, files):
    part_info = _make_part_info(tmp_path)
    _write_gem(part_info, files)

    proc = _run_build_commands(part_info, _make_plugin(part_info))

    assert proc.returncode != 0
    assert "expected exactly one gemspec" in proc.stderr


@requires_ruby
@pytest.mark.skipif(shutil.which("make") is None, reason="requires make")
def test_native_extension_fails(tmp_path):
    part_info = _make_part_info(tmp_path)
    _write_gem(
        part_info,
        {
            "native.gemspec": EXT_GEMSPEC,
            "ext/native/extconf.rb": EXT_EXTCONF,
            "lib/native.rb": "module Native; end\n",
        },
    )

    proc = _run_build_commands(part_info, _make_plugin(part_info))

    assert proc.returncode != 0
    assert "native extensions are not supported" in proc.stderr
