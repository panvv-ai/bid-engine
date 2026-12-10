"""动态 LLM 与 Embedding 客户端工厂。"""

from __future__ import annotations

import asyncio
import logging
import random
from collections.abc import AsyncIterator, Callable
from typing import Any, Sequence

import httpx
from langchain_openai import ChatOpenAI

from app.config import get_settings
from app.core.models import EmbeddingConfig, LLMConfig

logger = logging.getLogger(__name__)

# 进程内缓存不支持 dimensions 可选参数的 (endpoint, model)，避免每次检索先打一次 400 再降级
_EMBED_NO_DIM_ENDPOINTS: set[tuple[str, str]] = set()

_FATAL_ERROR_MARKERS = (
    "Error code: 400",
    "Error code: 401",
    "Error code: 403",
    "Error code: 404",
    "Error code: 422",
    "AuthenticationError",
    "PermissionDeniedError",
    "InvalidApiKey",
    "AccessDenied",
    "IP access denied",
    "model_not_found",
)

_TRANSIENT_ERROR_MARKERS = (
    "Error code: 429",
    "Error code: 500",
    "Error code: 502",
    "Error code: 503",
    "Error code: 504",
    "RateLimitError",
    "Too Many Requests",
    "APITimeoutError",
    "APIConnectionError",
    "InternalServerError",
    "ServiceUnavailable",
    "ReadTimeout",
    "ConnectTimeout",
    "RemoteProtocolError",
)


def is_fatal_llm_error(exc: BaseException) -> bool:
    """判断是否为项目级致命错误（鉴权/参数/IP受限/模型不存在），应立即中止而非重试或单章吞错。"""
    status_code = getattr(exc, "status_code", None)
    if isinstance(status_code, int) and status_code in (400, 401, 403, 404, 422):
        return True
    msg = str(exc)
    return any(marker in msg for marker in _FATAL_ERROR_MARKERS)


def is_transient_llm_error(exc: BaseException) -> bool:
    """判断是否为可退避重试的瞬时故障（限流 429、5xx、连接/读取超时）。"""
    if is_fatal_llm_error(exc):
        return False
    if isinstance(exc, (TimeoutError, asyncio.TimeoutError, httpx.TimeoutException, httpx.TransportError)):
        return True
    status_code = getattr(exc, "status_code", None)
    if isinstance(status_code, int) and (status_code == 429 or status_code >= 500):
        return True
    msg = str(exc)
    return any(marker in msg for marker in _TRANSIENT_ERROR_MARKERS)


def _extract_retry_after_sec(exc: BaseException) -> float | None:
    response = getattr(exc, "response", None)
    headers = getattr(response, "headers", None)
    if not headers:
        return None
    raw = headers.get("retry-after") or headers.get("Retry-After")
    if not raw:
        return None
    try:
        val = float(str(raw).strip())
        if val > 0:
            return min(val, 60.0)
    except ValueError:
        return None
    return None


def compute_backoff_sec(exc: BaseException, attempt: int, *, base_sec: float = 2.0, cap_sec: float = 32.0) -> float:
    retry_after = _extract_retry_after_sec(exc)
    if retry_after is not None:
        return retry_after
    exp = min(cap_sec, base_sec * (2 ** max(0, attempt - 1)))
    return exp + random.uniform(0.0, min(1.0, exp * 0.25))


async def invoke_llm_with_retry(
    llm: Any,
    messages: list[Any],
    *,
    max_attempts: int = 3,
    base_delay_sec: float = 2.0,
    label: str = "llm",
) -> Any:
    """节点级 LLM 非流式调用封装：对 429/5xx/超时执行指数退避 + Retry-After 尊重，致命错误立即抛出。"""
    last_exc: BaseException | None = None
    for attempt in range(1, max(1, max_attempts) + 1):
        try:
            return await llm.ainvoke(messages)
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            last_exc = exc
            if attempt >= max_attempts or not is_transient_llm_error(exc):
                raise
            delay = compute_backoff_sec(exc, attempt, base_sec=base_delay_sec)
            logger.warning(
                "%s transient error (attempt %d/%d), retrying in %.2fs: %s",
                label,
                attempt,
                max_attempts,
                delay,
                str(exc)[:200],
            )
            await asyncio.sleep(delay)
    if last_exc is not None:
        raise last_exc
    raise RuntimeError(f"{label} failed without exception")


async def stream_llm_with_retry(
    llm: Any,
    messages: list[Any],
    *,
    max_attempts: int = 4,
    base_delay_sec: float = 2.0,
    on_retry: Callable[[int], None] | None = None,
    label: str = "llm_stream",
) -> AsyncIterator[Any]:
    """节点级 LLM 流式调用封装：瞬时故障时退避重拉并通过 on_retry 回调通知调用方重置缓冲。"""
    for attempt in range(1, max(1, max_attempts) + 1):
        if attempt > 1 and on_retry is not None:
            on_retry(attempt)
        try:
            async for chunk in llm.astream(messages):
                yield chunk
            return
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            if attempt >= max_attempts or not is_transient_llm_error(exc):
                raise
            delay = compute_backoff_sec(exc, attempt, base_sec=base_delay_sec)
            logger.warning(
                "%s transient stream error (attempt %d/%d), retrying in %.2fs: %s",
                label,
                attempt,
                max_attempts,
                delay,
                str(exc)[:200],
            )
            await asyncio.sleep(delay)


def normalize_openai_endpoint(base_url: str, endpoint_path: str) -> str:
    """将 base_url 与 endpoint_path 归一化为完整 OpenAI 兼容端点地址。"""
    base = (base_url or "").strip().rstrip("/")
    path = (endpoint_path or "").strip()
    if not path:
        return base
    if not path.startswith("/"):
        path = "/" + path
    if base.endswith(path):
        return base
    # 若 base_url 末尾没有 /v1，且 path 以 /embeddings 或 /chat/completions 开头，按原样拼接（与 Go 侧保持一致）
    return f"{base}{path}"


def build_chat_model(cfg: LLMConfig, *, streaming: bool = False) -> ChatOpenAI:
    """根据 Go 透传的 LLMConfig 构造 ChatOpenAI 实例。"""
    base_url = cfg.base_url.strip().rstrip("/")
    # ChatOpenAI 内部会自动追加 /chat/completions 或 /responses
    for suffix in ("/chat/completions", "/responses"):
        if base_url.endswith(suffix):
            base_url = base_url[: -len(suffix)]
            break

    use_responses = cfg.endpoint_path.strip().rstrip("/").endswith("/responses")
    # 关闭 OpenAI SDK 内部短重试（0.4s/0.8s），统一交由上层节点级指数退避 + Retry-After 控制
    kwargs = {
        "model": cfg.model.strip(),
        "api_key": cfg.api_key.strip(),
        "base_url": base_url,
        "temperature": cfg.temperature,
        "max_tokens": cfg.max_output_tokens if cfg.max_output_tokens > 0 else None,
        "streaming": streaming,
        "max_retries": 0,
        "request_timeout": 120.0,
    }
    if use_responses:
        kwargs["use_responses_api"] = True
    return ChatOpenAI(**kwargs)


async def embed_texts(
    cfg: EmbeddingConfig,
    texts: Sequence[str],
    *,
    timeout_sec: float | None = None,
) -> tuple[list[list[float]], int]:
    """调用 OpenAI 兼容 /embeddings 端点批量向量化文本，返回 (vectors, dim)。"""
    if not texts:
        return [], cfg.dimensions

    settings = get_settings()
    api_key = (cfg.api_key or "").strip()
    if not api_key or not api_key.isascii() or any(ch.isspace() for ch in api_key):
        raise ValueError(
            "Embedding API Key 包含中文字符、全角符号或空白，请在系统模型配置中检查并仅保留纯密钥（如 sk- 开头）"
        )
    endpoint = normalize_openai_endpoint(
        cfg.base_url,
        cfg.endpoint_path or "/embeddings",
    )
    headers = {
        "Authorization": f"Bearer {api_key}",
        "Content-Type": "application/json",
    }
    batch_size = max(1, settings.embedding_batch_size)
    timeout = timeout_sec or settings.embedding_timeout_sec

    all_vectors: list[list[float]] = []
    detected_dim = 0
    model_name = cfg.model.strip()
    cache_key = (endpoint, model_name)

    async with httpx.AsyncClient(timeout=timeout) as client:
        for start in range(0, len(texts), batch_size):
            chunk = [t if t.strip() else " " for t in texts[start : start + batch_size]]
            payload: dict = {
                "model": model_name,
                "input": chunk,
            }
            if cfg.dimensions and cfg.dimensions > 0 and cache_key not in _EMBED_NO_DIM_ENDPOINTS:
                payload["dimensions"] = cfg.dimensions

            resp = await client.post(endpoint, headers=headers, json=payload)
            # 某些兼容服务不支持可选 dimensions 参数，遇到 400 时自动去参重试并记忆该端点能力
            if resp.status_code == 400 and "dimensions" in payload:
                payload.pop("dimensions", None)
                resp = await client.post(endpoint, headers=headers, json=payload)
                if resp.status_code < 400:
                    _EMBED_NO_DIM_ENDPOINTS.add(cache_key)

            if resp.status_code >= 400:
                body_preview = resp.text[:300]
                raise RuntimeError(
                    f"embedding request failed ({resp.status_code}): {body_preview}"
                )

            data = resp.json()
            rows = data.get("data") or []
            rows_sorted = sorted(rows, key=lambda item: item.get("index", 0))
            if len(rows_sorted) != len(chunk):
                raise RuntimeError(
                    f"embedding count mismatch: expected {len(chunk)}, got {len(rows_sorted)}"
                )
            for row in rows_sorted:
                vec = [float(v) for v in (row.get("embedding") or [])]
                if not vec:
                    raise RuntimeError("embedding provider returned empty vector")
                if detected_dim == 0:
                    detected_dim = len(vec)
                elif len(vec) != detected_dim:
                    raise RuntimeError(
                        f"inconsistent embedding dimension: {len(vec)} vs {detected_dim}"
                    )
                all_vectors.append(vec)

            # 小让步，避免大批量请求阻塞事件循环
            await asyncio.sleep(0)

    return all_vectors, detected_dim
