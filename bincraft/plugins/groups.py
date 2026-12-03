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

"""Base-specific plugin groups for Bincraft (in bincraft mode)."""

from craft_parts.plugins import PluginGroup
from craft_parts.plugins.base import Plugin
from craft_parts.plugins.dump_plugin import DumpPlugin
from craft_parts.plugins.make_plugin import MakePlugin
from craft_parts.plugins.nil_plugin import NilPlugin
from craft_parts.plugins.plugins import PluginType

from bincraft import const


def get_app_plugins(base: str | None, mode: const.ProjectType) -> dict[str, PluginType]:
    """Get a dict of application-specific plugins for a given base."""
    from craft_parts.plugins.python_plugin import PythonPlugin as PythonPluginV1
    from craft_parts.plugins.python_v2.python_plugin import (
        PythonPlugin as PythonPluginV2,
    )

    from bincraft.plugins.autotools_plugin import AutotoolsPlugin
    from bincraft.plugins.cargo import CargoPlugin
    from bincraft.plugins.dart_plugin import DartPlugin
    from bincraft.plugins.flutter_plugin import FlutterPlugin
    from bincraft.plugins.go.go_plugin import GoPlugin
    from bincraft.plugins.js_npm_deps_plugin import JsNpmDepsPlugin
    from bincraft.plugins.js_plugin import JsPlugin
    from bincraft.plugins.maven_plugin import MavenPlugin as BincraftMavenPlugin
    from bincraft.plugins.python_plugin import PythonPlugin
    from bincraft.plugins.sourcecraft.maven_plugin import (
        MavenPlugin as SourcecraftMavenPlugin,
    )

    plugins: dict[str, PluginType] = {}

    if mode == const.ProjectType.SOURCECRAFT:
        plugins = {
            "maven": SourcecraftMavenPlugin,
            "python": PythonPluginV2,
        }

        if base is None:
            # if the base is missing, assume the latest stable base for now.
            base = "ubuntu@24.04"

        if base in const.PYTHON_V1_BASES:
            plugins["python"] = PythonPluginV1
    else:
        plugins = {
            "autotools": AutotoolsPlugin,
            "cargo": CargoPlugin,
            "go": GoPlugin,
            "js": JsPlugin,
            "js-npm-deps": JsNpmDepsPlugin,
            "maven": BincraftMavenPlugin,
            "python": PythonPlugin,
            "dart": DartPlugin,
            "flutter": FlutterPlugin,
        }

    return plugins


def get_plugin_group(
    build_base: str,
    mode: const.ProjectType,
) -> dict[str, type[Plugin]] | None:
    """Get the full set of plugins for a given base and mode."""
    group: dict[str, type[Plugin]]
    if mode == const.ProjectType.BINCRAFT:
        # Baseline Craft Parts plugins that work on the base
        group = _BINCRAFT_DEFAULT.copy()
    else:
        group = _SOURCECRAFT_DEFAULT.copy()  # ty: ignore[invalid-assignment]

    # Bincraft-specific overrides/additions
    group |= get_app_plugins(build_base, mode)
    return group


# Minimal set of plugins that are expected to work on all supported bases.
# At the moment this list is tiny - only a handful of plugins have any chance of working,
# and even then it's mostly for tests.
_BINCRAFT_DEFAULT: dict[str, type[Plugin]] = {
    "dump": DumpPlugin,
    "make": MakePlugin,
    "nil": NilPlugin,
}

# Legacy sourcecraft "supports" all plugins.
_SOURCECRAFT_DEFAULT = PluginGroup.DEFAULT.value
