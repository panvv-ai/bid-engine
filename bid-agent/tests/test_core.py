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
