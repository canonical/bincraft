"""Pydantic type annotations for Cargo-related constraints."""

from __future__ import annotations

import re
from typing import Annotated

from pydantic import BeforeValidator, Field

CARGO_FEATURE_PATTERN = re.compile(
    "(?x)^"
    r"(?:(?P<package> [\w\-\+\.]+ )/)?"
    r"(?P<feature> [\w\-\+\.]+ )"
    "$"
)

CARGO_IDENT_PATTERN = re.compile(r"^[\w\-\+\.]+$")


def _validate_cargo_feature(feature: str) -> CargoFeature:
    if feature.count("/") > 1:
        raise ValueError(f"multiple slashes in feature `{feature}` is not allowed")
    if not CARGO_FEATURE_PATTERN.match(feature):
        raise ValueError(f"invalid feature: `{feature}")
    return feature


def _validate_cargo_ident(ident: str) -> CargoIdent:
    if not CARGO_IDENT_PATTERN.match(ident):
        raise ValueError(f"invalid identifier: {ident}")
    return ident


CargoFeature = Annotated[
    str,
    BeforeValidator(_validate_cargo_feature),
    Field(description="cargo feature", pattern=CARGO_FEATURE_PATTERN),
]

CargoIdent = Annotated[
    str,
    BeforeValidator(_validate_cargo_ident),
    Field(pattern=CARGO_IDENT_PATTERN),
]
