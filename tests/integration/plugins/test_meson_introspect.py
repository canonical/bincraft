#  This file is part of bincraft.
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
"""Integration tests for Meson introspection."""

import pathlib
import shutil

import pytest
from bincraft.plugins import meson_introspect

pytestmark = pytest.mark.skipif(
    shutil.which("meson") is None, reason="meson is not installed"
)


def test_introspect_source(tmp_path):
    (tmp_path / "meson.build").write_text(
        "project('demo', version: '1.0')\ndependency('zlib', required: false)\n"
    )
    (tmp_path / "meson_options.txt").write_text(
        "option('fast', type: 'boolean', value: true, description: 'Go fast')\n"
    )

    result = meson_introspect.introspect_source(tmp_path)

    assert result.project.name == "demo"
    assert [(d.name, d.required) for d in result.dependencies] == [("zlib", False)]
    assert [(o.name, o.value) for o in result.user_options] == [("fast", True)]


KINDS_PROJECT = pathlib.Path(__file__).parent / "data" / "meson_kinds"

KINDS_DEPENDENCIES = [
    "zlib",
    "ZLIB",
    "sdl2",
    "threads",
    "openmp",
    "dl",
    "curses",
    "boost",
    "qt5",
    "gtest",
    "sdl2",
    "foo-missing",
    "gio-2.0",
    "gmodule-2.0",
    "ZLIB",
    "unknown",
    "libpng",
]


def test_source_dependencies():
    result = meson_introspect.introspect_source(KINDS_PROJECT)
    by_name = {}
    for dep in result.dependencies:
        by_name.setdefault(dep.name, dep)

    assert [d.name for d in result.dependencies] == KINDS_DEPENDENCIES
    assert by_name["threads"].required is True
    assert by_name["zlib"].required is False
    assert by_name["foo-missing"].has_fallback
    assert by_name["libpng"].conditional
    assert result.dependencies[10].required is None
    assert result.dependencies[10].version == (">=2.0",)


def test_source_dependency_methods():
    result = meson_introspect.introspect_source(KINDS_PROJECT)

    kinds = [(d.name, d.kind) for d in result.dependencies]
    assert kinds[:3] == [
        ("zlib", "pkgconfig"),
        ("ZLIB", "cmake"),
        ("sdl2", "config-tool"),
    ]
    assert ("curses", "unknown") in kinds
    assert ("threads", "unknown") in kinds


def test_source_libraries_and_programs():
    result = meson_introspect.introspect_source(KINDS_PROJECT)

    assert [lib.name for lib in result.libraries] == ["m", "z", "nonexistent"]
    assert [p.name for p in result.programs] == ["sh", "nonexistent-tool"]


def test_source_dependency_names_from_loops():
    result = meson_introspect.introspect_source(KINDS_PROJECT)

    loop_deps = [d for d in result.dependencies if d.name in ("gio-2.0", "gmodule-2.0")]
    assert [d.required for d in loop_deps] == [False, False]
    assert all(d.conditional for d in loop_deps)
    unresolved = [d for d in result.dependencies if d.name == "unknown"]
    assert len(unresolved) == 1
    assert unresolved[0].required is False


def test_loop_over_the_keys_of_a_dictionary(tmp_path):
    (tmp_path / "meson.build").write_text(
        "project('keys')\n"
        "foreach name, options : {'a': ['x=1'], 'b': []}\n"
        "  dependency(name, method: 'cmake', required: false)\n"
        "endforeach\n"
        "deps = {'c': ['y=1']}\n"
        "foreach name, options : deps\n"
        "  dependency(name, method: 'cmake', required: false)\n"
        "endforeach\n"
    )

    result = meson_introspect.introspect_source(tmp_path)

    assert [(d.name, d.kind) for d in result.dependencies] == [
        ("a", "cmake"),
        ("b", "cmake"),
        ("c", "cmake"),
    ]


def test_subdirectories_are_scanned_where_they_are_called(tmp_path):
    (tmp_path / "sub").mkdir()
    (tmp_path / "meson.build").write_text(
        "project('order')\n"
        "dependency('a', method: 'cmake', required: false)\n"
        "subdir('sub')\n"
        "dependency('c', method: 'config-tool', required: false)\n"
        "if false\n"
        "  subdir('removed')\n"
        "endif\n"
    )
    (tmp_path / "sub" / "meson.build").write_text(
        "dependency('b', method: 'pkg-config', required: false)\n"
    )

    result = meson_introspect.introspect_source(tmp_path)

    assert [(d.name, d.kind) for d in result.dependencies] == [
        ("a", "cmake"),
        ("b", "pkgconfig"),
        ("c", "config-tool"),
    ]


def test_variables_set_in_a_subdirectory_are_seen_by_the_parent(tmp_path):
    (tmp_path / "sub").mkdir()
    (tmp_path / "sub" / "meson.build").write_text("name = 'from-child'\n")
    (tmp_path / "meson.build").write_text(
        "project('scope')\n"
        "name = 'from-parent'\n"
        "subdir('sub')\n"
        "foreach n : [name]\n"
        "  dependency(n, method: 'cmake', required: false)\n"
        "endforeach\n"
    )

    result = meson_introspect.introspect_source(tmp_path)

    # meson has one scope: what a subdirectory assigns is seen after subdir()
    assert [(d.name, d.kind) for d in result.dependencies] == [("from-child", "cmake")]


def test_subdirectories_from_variables(tmp_path):
    for name in ("a", "b"):
        (tmp_path / name).mkdir()
        (tmp_path / name / "meson.build").write_text(
            f"dependency('{name}-dep', method: 'cmake', required: false)\n"
        )
    (tmp_path / "meson.build").write_text(
        "project('vars')\n"
        "dependency('first', required: false)\n"
        "dirs = ['a', 'b']\n"
        "foreach d : dirs\n"
        "  subdir(d)\n"
        "endforeach\n"
        "dependency('last', method: 'config-tool', required: false)\n"
    )

    result = meson_introspect.introspect_source(tmp_path)

    # meson skips subdir() calls on a variable, so those come from the AST
    assert [(d.name, d.kind, d.required) for d in result.dependencies] == [
        ("first", "unknown", False),
        ("a-dep", "cmake", False),
        ("b-dep", "cmake", False),
        ("last", "config-tool", False),
    ]


def test_source_languages():
    result = meson_introspect.introspect_source(KINDS_PROJECT)

    assert result.languages == ("c", "vala", "cpp")


def test_source_libraries_and_programs_requirement():
    result = meson_introspect.introspect_source(KINDS_PROJECT)

    assert [(lib.name, lib.required) for lib in result.libraries] == [
        ("m", False),
        ("z", False),
        ("nonexistent", False),
    ]
    assert [(p.name, p.required) for p in result.programs] == [
        ("sh", True),
        ("nonexistent-tool", False),
    ]


def test_lookups_in_branches_and_with_other_compilers(tmp_path):
    (tmp_path / "meson.build").write_text(
        "project('branches')\n"
        "valac = meson.get_compiler('vala', required: false)\n"
        "valac.find_library('posix')\n"
        "valac.find_library('shipped', dirs: meson.current_source_dir())\n"
        "meson.get_compiler('c', required: false).find_library('m')\n"
        "if get_option('x')\n"
        "  find_program('in-branch')\n"
        "endif\n"
        "find_program(get_option('x') ? 'ternary' : 'other')\n"
    )
    (tmp_path / "meson_options.txt").write_text(
        "option('x', type: 'boolean', value: false)\n"
    )

    result = meson_introspect.introspect_source(tmp_path)

    assert [(lib.name, lib.language, lib.required) for lib in result.libraries] == [
        ("posix", "vala", True),
        ("m", "c", True),
    ]
    assert [(p.name, p.required) for p in result.programs] == [("in-branch", None)]


def test_subproject_calls(tmp_path):
    (tmp_path / "meson.build").write_text(
        "project('calls')\n"
        "subproject('direct')\n"
        "foreach name, options : {'a': ['x=1'], 'b': []}\n"
        "  subproject(name, default_options: options)\n"
        "endforeach\n"
        "subproject(meson.project_name())\n"
        "subproject('direct')\n"
    )

    result = meson_introspect.introspect_source(tmp_path)

    assert result.subproject_calls == ("direct", "a", "b")
    assert result.unnamed_subproject_calls == 1
