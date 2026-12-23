# Copyright 2026 The OpenRiti Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for the agent middleware (truncation + logging summary)."""

from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

import pytest
from langchain_core.messages import ToolMessage

from src.agent.middleware import (
    LoggingMiddleware,
    ToolErrorHandlerMiddleware,
    ToolResultTruncationMiddleware,
)
from src.agent.middleware.tool_result_truncation import _TRUNCATION_NOTICE


def _tool_request(name: str = "query_resource_metrics"):
    # The middleware only reads request.tool_call.get("name").
    return SimpleNamespace(tool_call={"name": name})


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("max_len", "keeps_notice"),
    [
        pytest.param(1, False, id="limit-1"),
        pytest.param(64, False, id="limit-64"),
        pytest.param(128, False, id="limit-128"),
        # The formatted notice is 129 chars for any 3-digit limit.
        pytest.param(129, False, id="limit-equals-notice-length"),
        pytest.param(130, True, id="limit-just-above-notice-length"),
        pytest.param(8000, True, id="limit-8000"),
    ],
)
async def test_truncation_truncates_oversized_string_result(max_len, keeps_notice):
    mw = ToolResultTruncationMiddleware()
    # Non-repeating content so a slice from the wrong end cannot pass as a prefix.
    big = "".join(str(i % 10) for i in range(10_000))
    msg = ToolMessage(content=big, tool_call_id="1")
    handler = AsyncMock(return_value=msg)
    notice = _TRUNCATION_NOTICE.format(original_len=len(big), max_len=max_len)
    assert (len(notice) < max_len) == keeps_notice

    with patch(
        "src.agent.middleware.tool_result_truncation.settings.tool_result_max_chars", max_len
    ):
        result = await mw.awrap_tool_call(_tool_request(), handler)

    assert result is msg
    assert len(result.content) == max_len
    if keeps_notice:
        assert result.content == big[: max_len - len(notice)] + notice
    else:
        assert result.content == big[:max_len]


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("max_len", "content"),
    [
        pytest.param(8000, "x" * 8000, id="equal-to-limit"),
        pytest.param(64, "x" * 64, id="equal-to-small-limit"),
        pytest.param(8000, "small", id="smaller-than-limit"),
    ],
)
async def test_truncation_passes_through_result_within_limit(max_len, content):
    mw = ToolResultTruncationMiddleware()
    msg = ToolMessage(content=content, tool_call_id="1")
    handler = AsyncMock(return_value=msg)

    with patch(
        "src.agent.middleware.tool_result_truncation.settings.tool_result_max_chars", max_len
    ):
        result = await mw.awrap_tool_call(_tool_request(), handler)

    assert result is msg
    assert result.content == content


@pytest.mark.asyncio
async def test_truncation_ignores_non_tool_message_result():
    mw = ToolResultTruncationMiddleware()
    sentinel = object()
    handler = AsyncMock(return_value=sentinel)
    result = await mw.awrap_tool_call(_tool_request(), handler)
    assert result is sentinel


def test_logging_tool_call_summary_empty_is_none():
    mw = LoggingMiddleware()
    assert mw.tool_call_summary() is None


def test_logging_tool_call_summary_serializes_calls():
    mw = LoggingMiddleware()
    mw.tool_calls.append({"name": "get_cloud_costs", "args": {"x": 1}, "elapsed": 0.1})
    summary = mw.tool_call_summary()
    assert summary is not None
    assert "get_cloud_costs" in summary


# ------------------------------------------------------- tool error handler


def _error_tool_request(name: str = "get_cloud_costs", call_id: str = "call-123"):
    # The error handler reads request.tool_call.get("name") and .get("id", "").
    return SimpleNamespace(tool_call={"name": name, "id": call_id})


@pytest.mark.asyncio
async def test_tool_error_handler_returns_error_tool_message_when_handler_raises():
    mw = ToolErrorHandlerMiddleware()
    handler = AsyncMock(side_effect=RuntimeError("boom"))

    result = await mw.awrap_tool_call(_error_tool_request(), handler)

    assert isinstance(result, ToolMessage)
    assert result.status == "error"


@pytest.mark.asyncio
async def test_tool_error_handler_preserves_tool_name_and_call_id():
    mw = ToolErrorHandlerMiddleware()
    handler = AsyncMock(side_effect=ValueError("boom"))

    result = await mw.awrap_tool_call(
        _error_tool_request(name="query_resource_metrics", call_id="abc-789"),
        handler,
    )

    assert result.name == "query_resource_metrics"
    assert result.tool_call_id == "abc-789"


@pytest.mark.asyncio
async def test_tool_error_handler_does_not_leak_exception_message():
    mw = ToolErrorHandlerMiddleware()
    secret = "postgres://user:s3cr3t@db:5432/finops"
    handler = AsyncMock(side_effect=RuntimeError(secret))

    result = await mw.awrap_tool_call(_error_tool_request(), handler)

    # The generic message is surfaced; the raw exception text is never echoed back.
    assert secret not in result.content
    assert "error occurred" in result.content.lower()


@pytest.mark.asyncio
async def test_tool_error_handler_passes_through_successful_result():
    mw = ToolErrorHandlerMiddleware()
    msg = ToolMessage(content="ok", tool_call_id="call-123", status="success")
    handler = AsyncMock(return_value=msg)

    result = await mw.awrap_tool_call(_error_tool_request(), handler)

    assert result is msg
