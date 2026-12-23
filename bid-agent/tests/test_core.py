"""Stage 0 核心单测（离线可运行，验证鉴权、URL 归一化、日期解析、RRF 融合与 SSE 编码）。"""

from datetime import date
import pytest
from fastapi import HTTPException

from app.config import Settings
from app.core.auth import require_tenant_context, verify_internal_token
from app.core.llm_factory import normalize_openai_endpoint
from app.core.models import MaterialIndexItem
from app.core.sse import format_sse, heartbeat_sse
from app.indexing.hybrid_search import (
    build_material_search_text,
    fuse_rrf_rankings,
    parse_valid_to_date,
)


def test_verify_internal_token_fail_closed():
    settings = Settings(internal_token="")
    with pytest.raises(HTTPException) as exc:
        verify_internal_token(x_internal_token="anything", settings=settings)
    assert exc.value.status_code == 503

    settings = Settings(internal_token="secret-token")
    with pytest.raises(HTTPException) as exc:
        verify_internal_token(x_internal_token="wrong", settings=settings)
    assert exc.value.status_code == 401

    # 匹配时放行
    verify_internal_token(x_internal_token="secret-token", settings=settings)


def test_require_tenant_context():
    ctx = require_tenant_context(x_user_id="7", x_company_id="42")
    assert ctx.user_id == 7
    assert ctx.company_id == 42

    # 个人售前账号允许未绑定公司（company_id=0 或省略）
    solo = require_tenant_context(x_user_id="1000000", x_company_id=None)
    assert solo.user_id == 1000000
    assert solo.company_id == 0

    with pytest.raises(HTTPException):
        require_tenant_context(x_user_id="0", x_company_id="42")
    with pytest.raises(HTTPException):
        require_tenant_context(x_user_id=None, x_company_id="42")


def test_normalize_openai_endpoint():
    assert (
        normalize_openai_endpoint("https://api.example.com/v1/", "/embeddings")
        == "https://api.example.com/v1/embeddings"
    )
    assert (
        normalize_openai_endpoint("https://api.example.com/v1/embeddings", "/embeddings")
        == "https://api.example.com/v1/embeddings"
    )


def test_parse_valid_to_date():
    assert parse_valid_to_date("2028-06-30") == date(2028, 6, 30)
    assert parse_valid_to_date("2027年3月5日") == date(2027, 3, 5)
    assert parse_valid_to_date("长期有效") is None


def test_build_material_search_text_and_rrf():
    item = MaterialIndexItem(
        material_id=10,
        material_type="qualification",
        name="ISO27001 信息安全管理体系认证",
        description="有效期至 2028 年",
        labels=["ISO27001", "信息安全"],
        structured_json={"cert_number": "IS-2025-001"},
        ocr_text="证书编号 IS-2025-001",
    )
    text = build_material_search_text(item)
    assert "ISO27001" in text
    assert "IS-2025-001" in text

    scores = fuse_rrf_rankings(
        [("qualification", 1), ("qualification", 2)],
        [("qualification", 2), ("qualification", 3)],
    )
    assert scores[("qualification", 2)] > scores[("qualification", 1)]
    assert scores[("qualification", 1)] > scores[("qualification", 3)]


def test_sse_formatting():
    out = format_sse("progress", {"done": 1})
    assert out == 'event: progress\ndata: {"done":1}\n\n'
    assert heartbeat_sse() == ": ping\n\n"


class _FakeLLMError(Exception):
    def __init__(self, message: str, status_code: int | None = None):
        super().__init__(message)
        self.status_code = status_code


def test_llm_retry_error_classification():
    from app.core.llm_factory import (
        is_fatal_llm_error,
        is_hard_fatal_llm_error,
        is_retryable_llm_error,
    )

    forbidden = _FakeLLMError("Error code: 403 - IP access denied", status_code=403)
    throttled = _FakeLLMError("Error code: 429 - Too Many Requests", status_code=429)
    bad_key = _FakeLLMError("Error code: 401 - InvalidApiKey", status_code=401)

    # 403 默认按限流处理：节点内先重试，耗尽后仍视为项目级致命错误
    assert is_retryable_llm_error(forbidden)
    assert is_fatal_llm_error(forbidden)
    assert not is_hard_fatal_llm_error(forbidden)

    assert is_retryable_llm_error(throttled)
    assert not is_fatal_llm_error(throttled)

    # Key 无效等确定性失败绝不重试
    assert not is_retryable_llm_error(bad_key)
    assert is_hard_fatal_llm_error(bad_key)


def test_llm_retry_schedule_is_graded(monkeypatch):
    from app.core import llm_factory

    monkeypatch.setattr(
        llm_factory,
        "get_settings",
        lambda: Settings(llm_retry_max_retries=3, llm_retry_delays_sec="5,15,30"),
    )
    monkeypatch.setattr(llm_factory.random, "uniform", lambda a, b: 0.0)
    err = _FakeLLMError("Error code: 403", status_code=403)
    assert llm_factory.resolve_max_attempts() == 4
    assert [llm_factory.compute_backoff_sec(err, n) for n in (1, 2, 3, 4)] == [5.0, 15.0, 30.0, 30.0]


def test_invoke_llm_with_retry_recovers_after_forbidden(monkeypatch):
    import asyncio

    from app.core import llm_factory

    monkeypatch.setattr(
        llm_factory,
        "get_settings",
        lambda: Settings(llm_retry_max_retries=3, llm_retry_delays_sec="1,2,3"),
    )
    sleeps: list[float] = []

    async def _fake_sleep(delay: float) -> None:
        sleeps.append(delay)

    monkeypatch.setattr(llm_factory.asyncio, "sleep", _fake_sleep)
    monkeypatch.setattr(llm_factory.random, "uniform", lambda a, b: 0.0)

    class _FlakyLLM:
        calls = 0

        async def ainvoke(self, _messages):
            _FlakyLLM.calls += 1
            if _FlakyLLM.calls < 3:
                raise _FakeLLMError("Error code: 403", status_code=403)
            return "ok"

    notices: list[tuple[int, int]] = []
    result = asyncio.run(
        llm_factory.invoke_llm_with_retry(
            _FlakyLLM(),
            [],
            on_backoff=lambda nxt, total, _d, _e: notices.append((nxt, total)),
        )
    )
    assert result == "ok"
    assert sleeps == [1.0, 2.0]
    assert notices == [(2, 4), (3, 4)]


def test_structured_output_cache_only_caches_deterministic_rejection():
    from app.core import llm_factory
    from app.core.models import LLMConfig

    cfg_a = LLMConfig(base_url="https://api.vendor-a.example/v1", api_key="k", model="m-struct")
    cfg_b = LLMConfig(base_url="https://api.vendor-b.example/v1", api_key="k", model="m-transient")
    try:
        assert llm_factory.supports_structured_output(cfg_a) is True
        # 500/429 瞬时故障不得写入缓存
        assert llm_factory.mark_structured_output_unsupported(cfg_b, _FakeLLMError("Error code: 503", status_code=503)) is False
        assert llm_factory.mark_structured_output_unsupported(cfg_b, _FakeLLMError("Error code: 429", status_code=429)) is False
        assert llm_factory.supports_structured_output(cfg_b) is True
        # 400 明确不支持结构化输出应写入缓存
        assert llm_factory.mark_structured_output_unsupported(cfg_a, _FakeLLMError("Error code: 400 response_format not supported", status_code=400)) is True
        assert llm_factory.supports_structured_output(cfg_a) is False
    finally:
        llm_factory._STRUCTURED_OUTPUT_UNSUPPORTED.discard(llm_factory._structured_output_key(cfg_a))
        llm_factory._STRUCTURED_OUTPUT_UNSUPPORTED.discard(llm_factory._structured_output_key(cfg_b))


def test_thinking_mode_mapping_and_rejection_cache():
    from app.core import llm_factory
    from app.core.models import LLMConfig

    ds_cfg = LLMConfig(
        base_url="https://dashscope.aliyuncs.com/compatible-mode/v1",
        api_key="k",
        model="glm-5.1",
        thinking_mode="off",
    )
    bm_cfg = LLMConfig(
        base_url="https://open.bigmodel.cn/api/paas/v4",
        api_key="k",
        model="glm-4.5",
        thinking_mode="off",
    )
    unknown_cfg = LLMConfig(
        base_url="https://custom.proxy.local/v1",
        api_key="k",
        model="custom-chat",
        thinking_mode="off",
    )
    try:
        assert llm_factory.resolve_thinking_extra_body(ds_cfg) == {"enable_thinking": False}
        assert llm_factory.resolve_thinking_extra_body(bm_cfg) == {"thinking": {"type": "disabled"}}
        assert llm_factory.resolve_thinking_extra_body(unknown_cfg) == {}

        # 500 瞬时不写入不支持缓存
        assert llm_factory.mark_thinking_param_unsupported(ds_cfg, _FakeLLMError("Error code: 500", status_code=500)) is False
        assert llm_factory.resolve_thinking_extra_body(ds_cfg) == {"enable_thinking": False}
        # 400 明确拒绝 enable_thinking 写入缓存，后续返回空 dict
        assert llm_factory.mark_thinking_param_unsupported(
            ds_cfg, _FakeLLMError("Error code: 400 unknown field enable_thinking", status_code=400)
        ) is True
        assert llm_factory.resolve_thinking_extra_body(ds_cfg) == {}
    finally:
        llm_factory._THINKING_PARAM_UNSUPPORTED.discard(llm_factory._structured_output_key(ds_cfg))
