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
"""Tests for bincraft's lint command."""

import argparse

import pytest
from bincraft.commands import LintCommand
from bincraft.commands.lint import _CliIgnore
from craft_application.lint import IgnoreConfig, IgnoreSpec


@pytest.mark.parametrize(
    ("rule", "expected"),
    [
        pytest.param("lint:rule", _CliIgnore("lint", "rule", None), id="no-glob"),
        pytest.param(
            "lint:rule=*.py", _CliIgnore("lint", "rule", "*.py"), id="all-fields"
        ),
        pytest.param("lint:*", _CliIgnore("lint", "*", None), id="all-lints"),
    ],
)
def test_cli_ignore_good(rule: str, expected: _CliIgnore) -> None:
    assert _CliIgnore.from_str(rule) == expected


@pytest.mark.parametrize(
    ("rule"),
    [
        pytest.param("lint:", id="no-rule"),
        pytest.param(":rule", id="no-lint"),
        pytest.param("hello", id="no-sep"),
        pytest.param("lint:=glob", id="no-rule-glob"),
        pytest.param("lint:rule=", id="empty-glob"),
    ],
)
def test_cli_ignore_bad(rule: str) -> None:
    with pytest.raises(argparse.ArgumentTypeError):
        _CliIgnore.from_str(rule)


@pytest.mark.parametrize(
    ("ignores", "expected"),
    [
        pytest.param(
            [_CliIgnore("lint", "rule", None)],
            {"lint": IgnoreSpec({"rule"}, {})},
            id="one",
        ),
        pytest.param(
            [_CliIgnore("lint", "rule", None), _CliIgnore("lint", "otherrule", None)],
            {"lint": IgnoreSpec({"rule", "otherrule"}, {})},
            id="two",
        ),
        pytest.param(
            [
                _CliIgnore("lint", "rule", "foo.py"),
                _CliIgnore("lint", "rule", "bar.py"),
            ],
            {"lint": IgnoreSpec(set(), {"rule": {"foo.py", "bar.py"}})},
            id="per-file",
        ),
        pytest.param(
            [
                _CliIgnore("lint", "rule", None),
                _CliIgnore("lint", "*", None),
                _CliIgnore("lint", "otherrule", None),
            ],
            {"lint": IgnoreSpec("*", {})},
            id="glob-takes-precedence",
        ),
    ],
)
def test_parse_ignore_config(ignores: list[_CliIgnore], expected: IgnoreConfig) -> None:
    assert LintCommand._parse_ignore_config(ignores) == expected
