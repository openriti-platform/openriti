# Copyright 2026 The OpenRiti Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for ``Settings._validate_backend_config`` and computed URL properties."""

import pytest

from src.config import Settings


def test_sqlite_default_uri_is_filled_in():
    s = Settings(report_backend="sqlite", sql_backend_uri="")
    assert s.sql_backend_uri == "sqlite+aiosqlite:///data/rca_reports.db"


def test_postgresql_requires_uri():
    with pytest.raises(ValueError, match="requires: sql_backend_uri"):
        Settings(report_backend="postgresql", sql_backend_uri="")


def test_scheme_must_match_backend():
    with pytest.raises(ValueError, match="must match report_backend"):
        Settings(report_backend="postgresql", sql_backend_uri="sqlite+aiosqlite:///x.db")


@pytest.mark.parametrize(
    ("backend", "uri"),
    [
        ("sqlite", "sqlite:///data/x.db"),
        ("sqlite", "sqlite+aiosqlite:///data/x.db"),
        ("postgresql", "postgresql://host/db"),
        ("postgresql", "postgresql+asyncpg://user:pass@host:5432/db"),
    ],
)
def test_matching_dialect_is_accepted(backend, uri):
    s = Settings(report_backend=backend, sql_backend_uri=uri)
    assert s.sql_backend_uri == uri


@pytest.mark.parametrize(
    ("backend", "uri"),
    [
        ("sqlite", "sqlite3:///data/x.db"),
        ("sqlite", "sqlitex:///data/x.db"),
        ("sqlite", "sqlite3+aiosqlite:///data/x.db"),
        ("postgresql", "postgresqlx://host/db"),
        ("postgresql", "postgresqlx+asyncpg://host/db"),
    ],
)
def test_dialect_sharing_backend_prefix_is_rejected(backend, uri):
    with pytest.raises(ValueError, match="must match report_backend"):
        Settings(report_backend=backend, sql_backend_uri=uri)


def test_bare_postgres_scheme_is_rejected():
    # The URI dialect must equal the report_backend value exactly; the bare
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
