# Copyright 2026 The OpenRiti Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for ``Settings._validate_backend_config`` and computed URL properties."""

import pytest
from pydantic import ValidationError

from src.config import Settings


def test_sqlite_default_uri_is_filled_in():
    s = Settings(report_backend="sqlite", sql_backend_uri="")
    assert s.sql_backend_uri == "sqlite+aiosqlite:///data/rca_reports.db"


def test_report_backend_defaults_to_sqlite(monkeypatch):
    monkeypatch.delenv("REPORT_BACKEND", raising=False)
    monkeypatch.delenv("SQL_BACKEND_URI", raising=False)
    s = Settings()
    assert s.report_backend == "sqlite"
    assert s.sql_backend_uri == "sqlite+aiosqlite:///data/rca_reports.db"


def test_sqlite_aiosqlite_uri_accepted():
    s = Settings(report_backend="sqlite", sql_backend_uri="sqlite+aiosqlite:///tmp/reports.db")
    assert s.sql_backend_uri == "sqlite+aiosqlite:///tmp/reports.db"


@pytest.mark.parametrize(
    ("backend", "uri"),
    [
        ("mysql", "mysql+pymysql://user:pass@host:3306/db"),
        ("mongodb", "mongodb://user:pass@host:27017/db"),
        ("not-a-backend", "not-a-backend://host/db"),
        ("", ""),
        ("mysql", ""),
    ],
)
def test_unsupported_report_backend_is_rejected(backend, uri):
    with pytest.raises(ValidationError) as exc_info:
        Settings(report_backend=backend, sql_backend_uri=uri)
    errors = exc_info.value.errors()
    assert len(errors) == 1
    assert errors[0]["loc"] == ("report_backend",)
    assert errors[0]["type"] == "literal_error"
    assert errors[0]["ctx"]["expected"] == "'sqlite' or 'postgresql'"


def test_postgresql_requires_uri():
    with pytest.raises(ValueError, match="requires: sql_backend_uri"):
        Settings(report_backend="postgresql", sql_backend_uri="")


def test_scheme_must_match_backend():
    with pytest.raises(ValueError, match="must match report_backend"):
        Settings(report_backend="postgresql", sql_backend_uri="sqlite+aiosqlite:///x.db")


def test_postgresql_asyncpg_dialect_accepted():
    s = Settings(
        report_backend="postgresql",
        sql_backend_uri="postgresql+asyncpg://user:pass@host:5432/db",
    )
    assert s.report_backend == "postgresql"


def test_bare_postgres_scheme_is_rejected():
    # The URI must literally start with the report_backend value; the bare
    # ``postgres://`` alias is not normalized.
    with pytest.raises(ValueError, match="must match report_backend"):
        Settings(
            report_backend="postgresql",
            sql_backend_uri="postgres://user:pass@host:5432/db",
        )


def test_observer_mcp_url_appends_mcp_and_strips_slash():
    s = Settings(observer_api_url="http://observer:8080/")
    assert s.observer_mcp_url == "http://observer:8080/mcp"


def test_openriti_mcp_url_appends_mcp_and_strips_slash():
    s = Settings(openriti_api_url="http://api.example.com/")
    assert s.openriti_mcp_url == "http://api.example.com/mcp"


def test_authz_service_url_strips_trailing_slash():
    s = Settings(openriti_api_url="http://api.example.com/")
    assert s.authz_service_url == "http://api.example.com"
