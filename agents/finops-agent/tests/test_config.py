# Copyright 2026 The OpenRiti Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for ``Settings`` validation."""

import pytest
from pydantic import ValidationError

from src.config import Settings


def test_sqlite_default_uri_is_filled_in():
    s = Settings(report_backend="sqlite", sql_backend_uri="")
    assert s.sql_backend_uri == "sqlite+aiosqlite:///data/finops_reports.db"


def test_postgresql_requires_uri():
    with pytest.raises(ValueError, match="requires: sql_backend_uri"):
        Settings(report_backend="postgresql", sql_backend_uri="")


def test_scheme_must_match_backend():
    with pytest.raises(ValueError, match="must match report_backend"):
        Settings(report_backend="postgresql", sql_backend_uri="sqlite+aiosqlite:///x.db")


def test_postgres_alias_is_normalized():
    # 'postgres' scheme is accepted as an alias for 'postgresql'.
    s = Settings(
        report_backend="postgresql",
        sql_backend_uri="postgres://user:pass@host:5432/db",
    )
    assert s.report_backend == "postgresql"


def test_postgresql_asyncpg_dialect_accepted():
    s = Settings(
        report_backend="postgresql",
        sql_backend_uri="postgresql+asyncpg://user:pass@host:5432/db",
    )
    assert s.report_backend == "postgresql"


def test_authz_service_url_strips_trailing_slash():
    s = Settings(openriti_api_url="http://api.example.com/")
    assert s.authz_service_url == "http://api.example.com"


def _assert_tool_result_max_chars_error(exc: ValidationError) -> None:
    errors = exc.errors()
    assert len(errors) == 1
    assert errors[0]["loc"] == ("tool_result_max_chars",)
    assert errors[0]["type"] == "greater_than_equal"


@pytest.mark.parametrize("value", [-1, -100, -10000])
def test_tool_result_max_chars_rejects_negative(value):
    with pytest.raises(ValidationError) as exc_info:
        Settings(tool_result_max_chars=value)
    _assert_tool_result_max_chars_error(exc_info.value)


@pytest.mark.parametrize("value", [0, 1, 64, 8000, 100000])
def test_tool_result_max_chars_accepts_non_negative(value):
    s = Settings(tool_result_max_chars=value)
    assert s.tool_result_max_chars == value


def test_tool_result_max_chars_default(monkeypatch):
    monkeypatch.delenv("TOOL_RESULT_MAX_CHARS", raising=False)
    assert Settings().tool_result_max_chars == 8000


def test_tool_result_max_chars_rejects_negative_env(monkeypatch):
    monkeypatch.setenv("TOOL_RESULT_MAX_CHARS", "-1")
    with pytest.raises(ValidationError) as exc_info:
        Settings()
    _assert_tool_result_max_chars_error(exc_info.value)
