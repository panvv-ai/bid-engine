"""动态 LLM 与 Embedding 客户端工厂。"""

from __future__ import annotations

import asyncio
from typing import Sequence

import httpx
from langchain_openai import ChatOpenAI

from app.config import get_settings
from app.core.models import EmbeddingConfig, LLMConfig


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
    kwargs = {
        "model": cfg.model.strip(),
        "api_key": cfg.api_key.strip(),
        "base_url": base_url,
        "temperature": cfg.temperature,
        "max_tokens": cfg.max_output_tokens if cfg.max_output_tokens > 0 else None,
        "streaming": streaming,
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

    async with httpx.AsyncClient(timeout=timeout) as client:
        for start in range(0, len(texts), batch_size):
            chunk = [t if t.strip() else " " for t in texts[start : start + batch_size]]
            payload: dict = {
                "model": cfg.model.strip(),
                "input": chunk,
            }
            if cfg.dimensions and cfg.dimensions > 0:
                payload["dimensions"] = cfg.dimensions

            resp = await client.post(endpoint, headers=headers, json=payload)
            # 某些兼容服务不支持可选 dimensions 参数，遇到 400 时自动去参重试一次
            if resp.status_code == 400 and "dimensions" in payload:
                payload.pop("dimensions", None)
                resp = await client.post(endpoint, headers=headers, json=payload)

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
