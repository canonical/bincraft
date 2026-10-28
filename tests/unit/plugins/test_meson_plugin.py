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
"""Unit tests for the Bincraft meson plugin."""

import pathlib
import sys

import pytest
from bincraft.plugins.meson_plugin import MesonPlugin
from craft_parts import Part, PartInfo, ProjectInfo


@pytest.fixture
def part_info(tmp_path):
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )
    part_info.arch_triplet_build_for = (  # ty: ignore[unresolved-attribute]
        "my-arch-triplet"
    )
    return part_info


def _plugin(part_info, **extra):
    properties = MesonPlugin.properties_class.unmarshal({"source": ".", **extra})
    return MesonPlugin(properties=properties, part_info=part_info)


def test_build_packages(part_info):
    assert _plugin(part_info).get_build_packages() == {
        "apt-file",
        "meson",
        "ninja-build",
        "pkgconf",
    }


def test_build_packages_without_dependency_resolution(part_info):
    plugin = _plugin(part_info, **{"meson-resolve-dependencies": False})

    assert plugin.get_build_packages() == {"meson", "ninja-build", "pkgconf"}


SETUP_LINE = (
    'meson setup "${CRAFT_PART_BUILD}/_meson" "${CRAFT_PART_SRC_WORK}" '
    "--backend=ninja --wrap-mode=nofallback --prefix=/usr --bindir=bin --sbindir=sbin "
    "--libdir=lib/my-arch-triplet --libexecdir=libexec "
    "--includedir=include --datadir=share --sysconfdir=/etc "
    "--localstatedir=/var"
)


def test_get_build_commands(part_info):
    assert _plugin(part_info).get_build_commands() == [
        "apt-file update",
        (
            f'packages=$("{sys.executable}" -m bincraft.plugins.meson_deps '
            '"${CRAFT_PART_SRC_WORK}" --arch-triplet my-arch-triplet)'
        ),
        (
            '[ -z "${packages}" ] || '
            "apt-get install --yes --no-install-recommends ${packages}"
        ),
        SETUP_LINE,
        'meson compile -C "${CRAFT_PART_BUILD}/_meson"',
        'meson install -C "${CRAFT_PART_BUILD}/_meson" --destdir "${CRAFT_PART_INSTALL}"',
    ]


def test_get_build_commands_without_dependency_resolution(part_info):
    plugin = _plugin(part_info, **{"meson-resolve-dependencies": False})

    assert plugin.get_build_commands() == [
        SETUP_LINE,
        'meson compile -C "${CRAFT_PART_BUILD}/_meson"',
        'meson install -C "${CRAFT_PART_BUILD}/_meson" --destdir "${CRAFT_PART_INSTALL}"',
    ]


def test_meson_parameters(part_info):
    plugin = _plugin(part_info, **{"meson-parameters": ["-Dfoo=bar", "-Dbaz=true"]})

    setup = next(c for c in plugin.get_build_commands() if c.startswith("meson setup"))
    assert setup.endswith("--localstatedir=/var -Dfoo=bar -Dbaz=true")


def test_meson_parameters_are_quoted(part_info):
    plugin = _plugin(part_info, **{"meson-parameters": ["-Dname=a b", "-Dx=$HOME"]})

    setup = next(c for c in plugin.get_build_commands() if "--localstatedir" in c)
    assert setup.endswith("--localstatedir=/var '-Dname=a b' '-Dx=$HOME'")


PRIMED = {
    "usr/bin/gnome-calculator",
    "usr/bin/gcalccmd",
    "usr/sbin/admin-tool",
    "usr/libexec/gnome-calculator-search-provider",
    "usr/lib/x86_64-linux-gnu/libgcalc-2.so.1",
    "usr/lib/x86_64-linux-gnu/libgcalc-2.so.1.0.0",
    "usr/lib/x86_64-linux-gnu/libgcalc-2.so",
    "usr/lib/x86_64-linux-gnu/libstatic.a",
    "usr/lib/x86_64-linux-gnu/girepository-1.0/GCalc-2.typelib",
    "usr/lib/x86_64-linux-gnu/libweston-15/drm-backend.so",
    "usr/lib/x86_64-linux-gnu/pkgconfig/gcalc-2.pc",
    "usr/lib/x86_64-linux-gnu/cmake/GCalc/GCalcConfig.cmake",
    "usr/include/gcalc-2/gcalc.h",
    "usr/include/gcalc-2/sub/more.h",
    "usr/share/pkgconfig/other.pc",
    "usr/share/gir-1.0/GCalc-2.gir",
    "usr/share/vala/vapi/gcalc-2.vapi",
    "usr/share/applications/org.gnome.Calculator.desktop",
    "usr/share/icons/hicolor/scalable/apps/org.gnome.Calculator.svg",
    "usr/share/locale/fr/LC_MESSAGES/gnome-calculator.mo",
    "usr/share/glib-2.0/schemas/org.gnome.calculator.gschema.xml",
    "usr/share/standalone-file",
    "usr/share/help/C/gnome-calculator/index.page",
    "usr/share/man/man1/gcalccmd.1",
    "usr/share/doc/gnome-calculator/README",
    "usr/share/devhelp/books/GCalc-2/GCalc.html",
    "etc/gnome-calculator/calculator.conf",
    "opt/vendor/tool",
}

EXPECTED_SLICES = {
    "bins": [
        "/usr/bin/gcalccmd",
        "/usr/bin/gnome-calculator",
        "/usr/libexec/gnome-calculator-search-provider",
        "/usr/sbin/admin-tool",
    ],
    "libs": [
        "/usr/lib/x86_64-linux-gnu/girepository-1.0/GCalc-2.typelib",
        "/usr/lib/x86_64-linux-gnu/libgcalc-2.so.1",
        "/usr/lib/x86_64-linux-gnu/libgcalc-2.so.1.0.0",
        "/usr/lib/x86_64-linux-gnu/libweston-15/drm-backend.so",
    ],
    "dev": [
        "/usr/include/**",
        "/usr/lib/x86_64-linux-gnu/cmake/**",
        "/usr/lib/x86_64-linux-gnu/libgcalc-2.so",
        "/usr/lib/x86_64-linux-gnu/libstatic.a",
        "/usr/lib/x86_64-linux-gnu/pkgconfig/gcalc-2.pc",
        "/usr/share/gir-1.0/**",
        "/usr/share/pkgconfig/other.pc",
        "/usr/share/vala/**",
    ],
    "data": [
        "/opt/vendor/tool",
        "/usr/share/applications/**",
        "/usr/share/glib-2.0/**",
        "/usr/share/icons/**",
        "/usr/share/locale/**",
        "/usr/share/standalone-file",
    ],
    "doc": [
        "/usr/share/devhelp/**",
        "/usr/share/doc/**",
        "/usr/share/help/**",
        "/usr/share/man/**",
    ],
    "config": ["/etc/**"],
}


def _paths(files):
    return {pathlib.PurePosixPath(f) for f in files}


def test_get_slices():
    slices = MesonPlugin.get_slices(_paths(PRIMED), "my-part", is_multi_part=False)

    assert {name: sorted(s.contents) for name, s in slices.items()} == EXPECTED_SLICES
    assert all(value is None for s in slices.values() for value in s.contents.values())


def test_get_slices_of_a_part_in_a_multi_part_project():
    slices = MesonPlugin.get_slices(_paths(PRIMED), "my-part", is_multi_part=True)

    assert set(slices) == {f"{name}-my-part" for name in EXPECTED_SLICES}


def test_get_slices_leaves_out_empty_slices():
    primed = _paths({"usr/bin/tool"})

    slices = MesonPlugin.get_slices(primed, "my-part", is_multi_part=False)

    assert list(slices) == ["bins"]
