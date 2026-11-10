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
"""Introspection of Meson projects."""

from __future__ import annotations

import dataclasses
import json
import pathlib
import subprocess
import tempfile
from collections.abc import Callable
from typing import Any, TypeVar

from craft_cli import CraftError

_Key = TypeVar("_Key")


@dataclasses.dataclass(frozen=True)
class MesonDependency:
    """A dependency declared in a meson.build file.

    :param required: None when it depends on a value only known at configure
        time, such as a feature option.
    :param kind: How meson finds the dependency ("pkgconfig", "cmake",
        "config-tool", "system", "builtin", ...). It is known only for the
        calls that set a method.
    """

    name: str
    required: bool | None = True
    version: tuple[str, ...] = ()
    kind: str = "unknown"
    has_fallback: bool = False
    conditional: bool = False


@dataclasses.dataclass(frozen=True)
class MesonOption:
    """A build option declared by a Meson project."""

    name: str
    type: str
    value: Any
    section: str
    description: str = ""
    choices: tuple[str, ...] = ()


@dataclasses.dataclass(frozen=True)
class MesonLibrary:
    """A library looked up with find_library().

    :param required: None when it depends on a value only known at configure
        time, such as a feature option, or when it is looked up in a branch.
    :param language: The language of the compiler it is looked up with, when
        known, such as "vala" for a VAPI.
    """

    name: str
    required: bool | None = True
    language: str | None = None


@dataclasses.dataclass(frozen=True)
class MesonProgram:
    """A program looked up with find_program().

    :param required: None when it depends on a value only known at configure
        time, such as a feature option, or when it is looked up in a branch.
    """

    name: str
    required: bool | None = True


@dataclasses.dataclass(frozen=True)
class MesonProjectInfo:
    """Static information about a Meson project."""

    name: str
    version: str
    license: tuple[str, ...]
    subprojects: tuple[str, ...]


@dataclasses.dataclass(frozen=True)
class MesonIntrospection:
    """The result of introspecting a Meson project."""

    project: MesonProjectInfo
    dependencies: tuple[MesonDependency, ...]
    options: tuple[MesonOption, ...]
    libraries: tuple[MesonLibrary, ...] = ()
    programs: tuple[MesonProgram, ...] = ()
    languages: tuple[str, ...] = ()
    subproject_calls: tuple[str, ...] = ()
    unnamed_subproject_calls: int = 0

    @property
    def user_options(self) -> tuple[MesonOption, ...]:
        """Return only the options defined by the project itself."""
        return tuple(o for o in self.options if o.section == "user")


def introspect_source(project_dir: pathlib.Path) -> MesonIntrospection:
    """Introspect a Meson project from its sources, without configuring it.

    :param project_dir: The directory containing the top-level meson.build.

    :raises CraftError: If meson fails or returns unexpected output.
    """
    data = _run_introspect(
        project_dir / "meson.build", "--projectinfo", "--dependencies", "--buildoptions"
    )
    result = _parse(data)
    lookups = _scan_ast(project_dir)
    return dataclasses.replace(
        result,
        dependencies=lookups.apply_to(result.dependencies),
        libraries=tuple(
            MesonLibrary(name, required, language)
            for (name, language), required in _merge_lookups(lookups.libraries).items()
        ),
        programs=tuple(
            MesonProgram(name, required)
            for name, required in _merge_lookups(lookups.programs).items()
        ),
        languages=tuple(dict.fromkeys(lookups.languages)),
        subproject_calls=tuple(
            dict.fromkeys(name for names in lookups.subprojects for name in names)
        ),
        unnamed_subproject_calls=sum(1 for names in lookups.subprojects if not names),
    )


def read_build_info(build_dir: pathlib.Path, *sections: str) -> dict[str, Any]:
    """Read what meson knows about a configured build directory.

    Meson writes the introspection data of a build directory when configuring
    it, as "meson-info/intro-<section>.json", the same data as "meson
    introspect" reports. Reading it does not need meson, nor configuring again.

    :param build_dir: The build directory that meson configured.
    :param sections: The sections to read, such as "installed".

    :returns: The data of each section that could be read.
    """
    info: dict[str, Any] = {}
    for section in sections:
        path = build_dir / "meson-info" / f"intro-{section}.json"
        try:
            info[section] = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            continue
    return info


def _run_introspect(target: pathlib.Path, *flags: str) -> dict[str, Any]:
    try:
        result = subprocess.run(
            ["meson", "introspect", str(target), *flags],
            capture_output=True,
            text=True,
            check=True,
        )
    except FileNotFoundError as err:
        raise CraftError("Cannot introspect: 'meson' is not installed.") from err
    except subprocess.CalledProcessError as err:
        raise CraftError(
            f"meson introspect failed for {str(target)!r}.",
            details=(err.stderr or err.stdout or "").strip(),
        ) from err

    try:
        data = json.loads(result.stdout)
    except json.JSONDecodeError as err:
        raise CraftError("meson introspect returned invalid JSON.") from err
    if not isinstance(data, dict):
        raise CraftError("meson introspect returned unexpected output.")
    return data


_METHOD_KINDS = {
    "pkg-config": "pkgconfig",
    "cmake": "cmake",
    "config-tool": "config-tool",
    "system": "system",
    "builtin": "builtin",
    "extraframework": "extraframework",
    "dub": "dub",
    "qmake": "qmake",
    "sysconfig": "sysconfig",
}


@dataclasses.dataclass
class _DependencyCall:
    """A dependency() call found in a meson.build file.

    :param names: The names it can look up, several when it is called in a
        loop, or none when they cannot be known statically.
    :param literal: Whether the name is written as a string, which meson
        then reports as such.
    """

    names: tuple[str, ...]
    kind: str
    required: bool | None
    literal: bool

    def matches(self, name: str) -> bool:
        """Tell whether meson could have reported this call under that name."""
        if name == "unknown":
            return not self.literal
        return name in self.names

    def as_dependencies(self) -> list[MesonDependency]:
        """Return the dependencies of a call that meson did not report."""
        return [
            MesonDependency(
                name=name, required=self.required, kind=self.kind, conditional=True
            )
            for name in self.names
        ]


@dataclasses.dataclass
class _AstLookups:
    """The dependencies, libraries and programs looked up in meson.build files."""

    dependencies: list[_DependencyCall] = dataclasses.field(default_factory=list)
    libraries: list[tuple[tuple[str, str | None], bool | None]] = dataclasses.field(
        default_factory=list
    )
    programs: list[tuple[str, bool | None]] = dataclasses.field(default_factory=list)
    compilers: dict[str, str] = dataclasses.field(default_factory=dict)
    subprojects: list[tuple[str, ...]] = dataclasses.field(default_factory=list)
    branches: int = 0
    languages: list[str] = dataclasses.field(default_factory=list)

    def apply_to(
        self, dependencies: tuple[MesonDependency, ...]
    ) -> tuple[MesonDependency, ...]:
        """Complete the dependencies that meson introspected with the AST.

        Meson does not tell how a dependency is found, cannot name one that is
        looked up in a loop, and skips the subdirectories whose name comes from
        a variable. The AST knows about all of them.

        Both list the calls in the same order, so each dependency of meson is
        matched with the next call that it can come from. The calls that meson
        skipped are added, when their names are known.
        """
        result: list[MesonDependency] = []
        calls = self.dependencies
        position = 0
        for dep in dependencies:
            index = next(
                (i for i in range(position, len(calls)) if calls[i].matches(dep.name)),
                None,
            )
            if index is None:
                result.append(dep)
                continue
            for skipped in calls[position:index]:
                result.extend(skipped.as_dependencies())
            call = calls[index]
            position = index + 1
            names = call.names if dep.name == "unknown" and call.names else (dep.name,)
            kind = call.kind if call.kind != "unknown" else dep.kind
            result.extend(dataclasses.replace(dep, name=n, kind=kind) for n in names)
        for skipped in calls[position:]:
            result.extend(skipped.as_dependencies())
        return tuple(result)


def _merge_lookups(lookups: list[tuple[_Key, bool | None]]) -> dict[_Key, bool | None]:
    """Merge the lookups of the same name: required if any of them is."""
    merged: dict[_Key, bool | None] = {}
    for name, required in lookups:
        previous = merged.get(name, False)
        if previous is True or required is True:
            merged[name] = True
        elif previous is None or required is None:
            merged[name] = None
        else:
            merged[name] = False
    return merged


def _scan_ast(project_dir: pathlib.Path) -> _AstLookups:
    """Find the lookups made in meson.build, following subdir() calls.

    Meson can only introspect dependencies, but its AST also tells how a
    dependency is detected, and shows find_library() and find_program() calls.
    The files of the subdirectories are scanned where subdir() is called, with
    the variables known at that point, as meson does.
    """
    lookups = _AstLookups()
    _scan_file(project_dir, project_dir, lookups, {}, set())
    return lookups


def _scan_file(
    directory: pathlib.Path,
    project_dir: pathlib.Path,
    lookups: _AstLookups,
    scope: dict[str, list[str]],
    seen: set[pathlib.Path],
) -> None:
    path = directory / "meson.build"
    if path in seen or not path.is_file():
        return
    seen.add(path)

    def on_subdir(subdir: str, scope: dict[str, list[str]]) -> None:
        _scan_file(directory / subdir, project_dir, lookups, scope, seen)

    ast = _introspect_ast(path, is_root=directory == project_dir)
    _walk_ast(ast, lookups, scope, on_subdir)


def _introspect_ast(path: pathlib.Path, *, is_root: bool) -> dict[str, Any]:
    if is_root:
        return _run_introspect(path, "--ast")

    # Meson only accepts the AST of a file that starts with project().
    with tempfile.TemporaryDirectory() as tmp:
        wrapper = pathlib.Path(tmp) / "meson.build"
        wrapper.write_text("project('ast')\n" + path.read_text(encoding="utf-8"))
        return _run_introspect(wrapper, "--ast")


def _strings(node: object, scope: dict[str, list[str]]) -> list[str] | None:
    """Return the strings an AST node evaluates to, if they are known."""
    if not isinstance(node, dict):
        return None
    kind = node.get("node")
    if kind == "StringNode":
        return [node["value"]]
    if kind == "IdNode":
        return scope.get(node["value"])
    if kind == "ArrayNode":
        values = []
        for item in node["args"]["positional"]:
            item_values = _strings(item, scope)
            if item_values is None:
                return None
            values.extend(item_values)
        return values
    return None


def _first_string_arg(node: dict[str, Any]) -> str | None:
    positional = node.get("args", {}).get("positional", [])
    if positional and positional[0].get("node") == "StringNode":
        return positional[0]["value"]
    return None


def _walk_ast(
    node: object,
    lookups: _AstLookups,
    scope: dict[str, list[str]],
    on_subdir: Callable[[str, dict[str, list[str]]], None],
) -> None:
    if isinstance(node, list):
        for item in node:
            _walk_ast(item, lookups, scope, on_subdir)
        return
    if not isinstance(node, dict):
        return

    kind = node.get("node")
    if kind == "ForeachClauseNode":
        _walk_foreach(node, lookups, scope, on_subdir)
        return
    if kind in ("IfClauseNode", "TernaryNode"):
        lookups.branches += 1
        for value in node.values():
            _walk_ast(value, lookups, scope, on_subdir)
        lookups.branches -= 1
        return

    _record_call(node, lookups, scope, on_subdir)
    for value in node.values():
        _walk_ast(value, lookups, scope, on_subdir)
    if kind == "AssignmentNode":
        _record_assignment(node, lookups, scope)


def _record_call(
    node: dict[str, Any],
    lookups: _AstLookups,
    scope: dict[str, list[str]],
    on_subdir: Callable[[str, dict[str, list[str]]], None],
) -> None:
    """Record the lookup that a function or method call makes, if any."""
    kind = node.get("node")
    name = node.get("name")
    positional = node.get("args", {}).get("positional", [])
    if kind == "FunctionNode" and name == "dependency":
        names = (_strings(positional[0], scope) if positional else None) or []
        lookups.dependencies.append(
            _DependencyCall(
                names=tuple(names),
                kind=_method_kind(node),
                required=_required(node),
                literal=bool(positional) and positional[0].get("node") == "StringNode",
            )
        )
    elif kind == "FunctionNode" and name == "find_program":
        if program := _first_string_arg(node):
            lookups.programs.append((program, _lookup_required(node, lookups)))
    elif kind == "FunctionNode" and name in ("project", "add_languages"):
        skip = 1 if name == "project" else 0
        for arg in positional[skip:]:
            lookups.languages.extend(_strings(arg, scope) or [])
    elif kind == "FunctionNode" and name == "subproject":
        positional = node.get("args", {}).get("positional", [])
        names = (_strings(positional[0], scope) if positional else None) or []
        lookups.subprojects.append(tuple(names))
    elif kind == "FunctionNode" and name == "subdir":
        for subdir in (_strings(positional[0], scope) if positional else None) or []:
            on_subdir(subdir, scope)
    elif kind == "MethodNode" and name == "find_library":
        if library := _first_string_arg(node):
            language = _compiler_language(node.get("object"), lookups)
            # A VAPI looked up in given directories is one that the project
            # ships, as Vala has no system search path for them.
            if language != "vala" or _kwarg(node, "dirs") is None:
                lookups.libraries.append(
                    ((library, language), _lookup_required(node, lookups))
                )


def _record_assignment(
    node: dict[str, Any], lookups: _AstLookups, scope: dict[str, list[str]]
) -> None:
    """Record the strings or the compiler that a variable is set to, if known."""
    value = node.get("value", {})
    if language := _compiler_language(value, lookups):
        lookups.compilers[node["var_name"]] = language
    if value.get("node") == "DictNode":
        # Loops over a dictionary only need its keys to be known.
        scope[node["var_name"]] = _dict_keys(value)
    elif (values := _strings(value, scope)) is not None:
        scope[node["var_name"]] = values
    else:
        scope.pop(node["var_name"], None)


def _dict_keys(node: dict[str, Any]) -> list[str]:
    pairs = node["args"]["kwargs"]
    return [pair["key"]["value"] for pair in pairs if "value" in pair["key"]]


def _walk_foreach(
    node: dict[str, Any],
    lookups: _AstLookups,
    scope: dict[str, list[str]],
    on_subdir: Callable[[str, dict[str, list[str]]], None],
) -> None:
    _walk_ast(node["items"], lookups, scope, on_subdir)
    items = node["items"]
    varnames = node["varnames"]
    inner = {k: v for k, v in scope.items() if k not in varnames}
    match varnames, items.get("node"):
        case [key, value], "DictNode":
            inner[key] = _dict_keys(items)
            values = [pair["val"].get("value") for pair in items["args"]["kwargs"]]
            if all(isinstance(v, str) for v in values):
                inner[value] = values
        case [key, _], "IdNode":
            if (keys := scope.get(items["value"])) is not None:
                inner[key] = keys
        case [variable], _:
            if (values := _strings(items, scope)) is not None:
                inner[variable] = values
    _walk_ast(node["block"], lookups, inner, on_subdir)


def _compiler_language(node: object, lookups: _AstLookups) -> str | None:
    """Return the language of a compiler object, when it is known.

    This is either a call to meson.get_compiler() or a variable set to one.
    """
    if not isinstance(node, dict):
        return None
    if node.get("node") == "IdNode":
        return lookups.compilers.get(node["value"])
    if node.get("node") == "MethodNode" and node.get("name") == "get_compiler":
        return _first_string_arg(node)
    return None


def _lookup_required(node: dict[str, Any], lookups: _AstLookups) -> bool | None:
    """Return whether a lookup is required, unknown when made in a branch."""
    required = _required(node)
    return None if required is True and lookups.branches else required


def _kwarg(node: dict[str, Any], key: str) -> dict[str, Any] | None:
    for kwarg in node.get("args", {}).get("kwargs", []):
        if kwarg["key"].get("value") == key:
            return kwarg["val"]
    return None


def _method_kind(node: dict[str, Any]) -> str:
    value = _kwarg(node, "method")
    if value is not None and value.get("node") == "StringNode":
        return _METHOD_KINDS.get(value["value"], "unknown")
    return "unknown"


def _required(node: dict[str, Any]) -> bool | None:
    value = _kwarg(node, "required")
    if value is None:
        return True
    if value.get("node") == "BooleanNode":
        return value["value"]
    return None


def _parse_required(value: object) -> bool | None:
    return value if isinstance(value, bool) else None


def _parse(data: dict[str, Any]) -> MesonIntrospection:
    info = data.get("projectinfo", {})
    return MesonIntrospection(
        project=MesonProjectInfo(
            name=info.get("descriptive_name", ""),
            version=info.get("version", "undefined"),
            license=tuple(info.get("license", ())),
            subprojects=tuple(s["name"] for s in info.get("subprojects", ())),
        ),
        dependencies=tuple(
            MesonDependency(
                name=d["name"],
                required=_parse_required(d.get("required", True)),
                version=tuple(d.get("version", ())),
                has_fallback=d.get("has_fallback", False),
                conditional=d.get("conditional", False),
            )
            for d in data.get("dependencies", ())
        ),
        options=tuple(
            MesonOption(
                name=o["name"],
                type=o["type"],
                value=o["value"],
                section=o["section"],
                description=o.get("description", ""),
                choices=tuple(o.get("choices", ())),
            )
            for o in data.get("buildoptions", ())
        ),
    )
