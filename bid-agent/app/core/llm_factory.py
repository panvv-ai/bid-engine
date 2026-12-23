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
# 进程内缓存明确不支持原生 with_structured_output 的 (endpoint, model)，仅在确定性能力拒绝时写入
_STRUCTURED_OUTPUT_UNSUPPORTED: set[tuple[str, str]] = set()
# 进程内缓存明确拒绝思考控制参数（400/422）的 (endpoint, model)，自动降级为默认模式
_THINKING_PARAM_UNSUPPORTED: set[tuple[str, str]] = set()

_THINKING_REJECTION_MARKERS = (
    "enable_thinking",
    "thinking",
    "reasoning_effort",
    "unknown field",
    "extra_forbidden",
    "unexpected",
    "invalid parameter",
)

_STRUCTURED_UNSUPPORTED_MARKERS = (
    "response_format",
    "json_schema",
    "structured output",
    "tool_choice",
    "function calling",
    "not supported",
    "unsupported",
    "invalid parameter",
)

_HARD_FATAL_ERROR_MARKERS = (
    "Error code: 400",
    "Error code: 401",
    "Error code: 404",
    "Error code: 422",
    "AuthenticationError",
    "InvalidApiKey",
    "model_not_found",
)

# 403 语义含糊：既可能是 Key 无权限/IP 白名单，也常被弱模型网关用于限流、并发超限、IP 频控
_FORBIDDEN_ERROR_MARKERS = (
    "Error code: 403",
    "PermissionDeniedError",
    "AccessDenied",
    "IP access denied",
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

_DEFAULT_RETRY_DELAYS_SEC = (5.0, 15.0, 30.0)
_MAX_RETRY_DELAY_SEC = 120.0
_MAX_RETRIES_CEILING = 10

# 退避通知回调：(即将进行的第几次尝试, 最大尝试次数, 等待秒数, 触发异常)
BackoffNotifier = Callable[[int, int, float, BaseException], None]


def _status_code(exc: BaseException) -> int | None:
    status_code = getattr(exc, "status_code", None)
    return status_code if isinstance(status_code, int) else None


def _structured_output_key(cfg: LLMConfig) -> tuple[str, str]:
    endpoint = (
        normalize_openai_endpoint(cfg.base_url, cfg.endpoint_path)
        if cfg.base_url
        else ""
    )
    return (endpoint, (cfg.model or "").strip())


def supports_structured_output(cfg: LLMConfig | None) -> bool:
    """检查给定 (endpoint, model) 是否尚未被标记为不支持原生 with_structured_output。"""
    if cfg is None:
        return True
    return _structured_output_key(cfg) not in _STRUCTURED_OUTPUT_UNSUPPORTED


def is_structured_output_unsupported_error(exc: BaseException) -> bool:
    """判断异常是否为提供方明确不支持结构化输出（排除 429/5xx/超时/鉴权等瞬时或配置错误）。"""
    if is_transient_llm_error(exc) or is_forbidden_llm_error(exc):
        return False
    status_code = _status_code(exc)
    if status_code in (401, 404):
        return False
    if isinstance(exc, (NotImplementedError, AttributeError)):
        return True
    msg = str(exc).lower()
    if status_code in (400, 422):
        return True
    if "error code: 400" in msg or "error code: 422" in msg:
        return True
    return any(marker in msg for marker in _STRUCTURED_UNSUPPORTED_MARKERS)


def mark_structured_output_unsupported(cfg: LLMConfig | None, exc: BaseException) -> bool:
    """仅当提供方明确拒绝结构化输出时写入进程内缓存，避免后续每次调用先失败一次再降级。"""
    if cfg is None or not is_structured_output_unsupported_error(exc):
        return False
    key = _structured_output_key(cfg)
    if key not in _STRUCTURED_OUTPUT_UNSUPPORTED:
        _STRUCTURED_OUTPUT_UNSUPPORTED.add(key)
        logger.info("Cached structured-output unsupported endpoint=%s model=%s", key[0], key[1])
    return True


def resolve_thinking_extra_body(cfg: LLMConfig | None) -> dict[str, Any]:
    """根据厂商端点与模型名称，将抽象 thinking_mode 映射为对应 extra_body 参数。"""
    if cfg is None:
        return {}
    mode = (getattr(cfg, "thinking_mode", "default") or "default").strip().lower()
    if mode not in ("off", "low"):
        return {}
    if _structured_output_key(cfg) in _THINKING_PARAM_UNSUPPORTED:
        return {}
    base = (cfg.base_url or "").strip().lower()
    model = (cfg.model or "").strip().lower()

    if "dashscope" in base or "siliconflow" in base:
        if mode == "off":
            return {"enable_thinking": False}
        return {"enable_thinking": True, "thinking_budget": 1024}
    if "bigmodel.cn" in base or "volces.com" in base:
        if mode == "off":
            return {"thinking": {"type": "disabled"}}
        return {}
    if (
        "api.openai.com" in base
        or model.startswith(("o1", "o3", "o4", "gpt-5"))
    ):
        return {"reasoning_effort": "low"}
    if "qwen3" in model or "glm-5" in model or "glm-4.5" in model:
        if mode == "off":
            return {"enable_thinking": False}
    return {}


def is_thinking_param_rejection(exc: BaseException) -> bool:
    """判断错误是否为提供方对思考参数的确定性 400/422 拒绝。"""
    if is_transient_llm_error(exc) or is_forbidden_llm_error(exc):
        return False
    status_code = _status_code(exc)
    msg = str(exc).lower()
    if status_code not in (400, 422) and "error code: 400" not in msg and "error code: 422" not in msg:
        return False
    return any(marker in msg for marker in _THINKING_REJECTION_MARKERS)


def mark_thinking_param_unsupported(cfg: LLMConfig | None, exc: BaseException) -> bool:
    """若提供方拒绝思考控制参数则写入进程内缓存，后续调用自动恢复默认模式。"""
    if cfg is None or not is_thinking_param_rejection(exc):
        return False
    key = _structured_output_key(cfg)
    if key not in _THINKING_PARAM_UNSUPPORTED:
        _THINKING_PARAM_UNSUPPORTED.add(key)
        logger.info("Cached thinking-param unsupported endpoint=%s model=%s", key[0], key[1])
    return True


def is_hard_fatal_llm_error(exc: BaseException) -> bool:
    """确定性失败（参数错误/Key 无效/模型不存在），重试没有意义，必须立即失败。"""
    if _status_code(exc) in (400, 401, 404, 422):
        return True
    msg = str(exc)
    return any(marker in msg for marker in _HARD_FATAL_ERROR_MARKERS)


def is_forbidden_llm_error(exc: BaseException) -> bool:
    """403 拒绝访问（鉴权/IP 白名单/网关限流均可能），按配置决定是否先退避重试。"""
    if _status_code(exc) == 403:
        return True
    msg = str(exc)
    return any(marker in msg for marker in _FORBIDDEN_ERROR_MARKERS)


def is_fatal_llm_error(exc: BaseException) -> bool:
    """判断是否为项目级致命错误：节点内重试耗尽后仍出现该类错误应中止整篇，而非逐章重复撞墙。"""
    return is_hard_fatal_llm_error(exc) or is_forbidden_llm_error(exc)


def is_transient_llm_error(exc: BaseException) -> bool:
    """判断是否为可退避重试的瞬时故障（限流 429、5xx、连接/读取超时）。"""
    if is_fatal_llm_error(exc):
        return False
    if isinstance(exc, (TimeoutError, asyncio.TimeoutError, httpx.TimeoutException, httpx.TransportError)):
        return True
    status_code = _status_code(exc)
    if status_code is not None and (status_code == 429 or status_code >= 500):
        return True
    msg = str(exc)
    return any(marker in msg for marker in _TRANSIENT_ERROR_MARKERS)


def is_retryable_llm_error(exc: BaseException) -> bool:
    """节点级自动重试判定：瞬时故障必重试；403 依配置重试；确定性失败绝不重试。"""
    if is_hard_fatal_llm_error(exc):
        return False
    if is_forbidden_llm_error(exc):
        return bool(get_settings().llm_retry_on_forbidden)
    return is_transient_llm_error(exc)


def retry_delay_schedule() -> list[float]:
    """读取梯次重试间隔配置（秒）；非法配置回落默认 5s / 15s / 30s。"""
    delays: list[float] = []
    for part in str(get_settings().llm_retry_delays_sec or "").split(","):
        try:
            val = float(part.strip())
        except ValueError:
            continue
        if val > 0:
            delays.append(min(val, _MAX_RETRY_DELAY_SEC))
    return delays or list(_DEFAULT_RETRY_DELAYS_SEC)


def resolve_max_attempts(max_attempts: int | None = None) -> int:
    """总尝试次数 = 1 次首发 + 配置的重试次数；调用方显式传入正数时以调用方为准。"""
    if max_attempts is not None and max_attempts > 0:
        return max_attempts
    try:
        retries = int(get_settings().llm_retry_max_retries)
    except (TypeError, ValueError):
        retries = len(_DEFAULT_RETRY_DELAYS_SEC)
    return max(0, min(retries, _MAX_RETRIES_CEILING)) + 1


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


def compute_backoff_sec(exc: BaseException, attempt: int) -> float:
    """第 attempt 次失败后的等待时长：按梯次表取值，服务端 Retry-After 更长时以服务端为准，并叠加少量抖动错峰。"""
    schedule = retry_delay_schedule()
    planned = schedule[min(max(attempt, 1) - 1, len(schedule) - 1)]
    retry_after = _extract_retry_after_sec(exc)
    if retry_after is not None:
        planned = max(planned, retry_after)
    planned = min(planned, _MAX_RETRY_DELAY_SEC)
    return planned + random.uniform(0.0, min(2.0, planned * 0.1))


def describe_llm_error(exc: BaseException) -> str:
    """面向用户的错误类型简述（用于重试提示文案）。"""
    if is_forbidden_llm_error(exc):
        return "模型接口拒绝访问（403，可能为限流或 IP 频控）"
    status_code = _status_code(exc)
    msg = str(exc)
    if status_code == 429 or "Error code: 429" in msg or "RateLimitError" in msg or "Too Many Requests" in msg:
        return "模型接口限流（429）"
    if isinstance(exc, (TimeoutError, asyncio.TimeoutError, httpx.TimeoutException)) or "Timeout" in msg:
        return "模型接口响应超时"
    if (status_code is not None and status_code >= 500) or any(
        marker in msg for marker in ("Error code: 5", "InternalServerError", "ServiceUnavailable")
    ):
        return "模型服务暂时不可用"
    return "模型接口连接异常"


def _notify_backoff(
    on_backoff: BackoffNotifier | None,
    next_attempt: int,
    max_attempts: int,
    delay: float,
    exc: BaseException,
) -> None:
    if on_backoff is None:
        return
    try:
        on_backoff(next_attempt, max_attempts, delay, exc)
    except Exception:  # 通知失败不影响重试主流程
        logger.debug("retry notifier failed", exc_info=True)


async def invoke_llm_with_retry(
    llm: Any,
    messages: list[Any],
    *,
    max_attempts: int | None = None,
    on_backoff: BackoffNotifier | None = None,
    label: str = "llm",
) -> Any:
    """节点级 LLM 非流式调用封装：可重试错误按梯次间隔自动重试（默认 3 次），确定性失败立即抛出。"""
    total = resolve_max_attempts(max_attempts)
    last_exc: BaseException | None = None
    for attempt in range(1, total + 1):
        try:
            return await llm.ainvoke(messages)
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            last_exc = exc
            if attempt >= total or not is_retryable_llm_error(exc):
                raise
            delay = compute_backoff_sec(exc, attempt)
            logger.warning(
                "%s retryable error (attempt %d/%d), retrying in %.2fs: %s",
                label,
                attempt,
                total,
                delay,
                str(exc)[:200],
            )
            _notify_backoff(on_backoff, attempt + 1, total, delay, exc)
            await asyncio.sleep(delay)
    if last_exc is not None:
        raise last_exc
    raise RuntimeError(f"{label} failed without exception")


async def stream_llm_with_retry(
    llm: Any,
    messages: list[Any],
    *,
    max_attempts: int | None = None,
    on_retry: Callable[[int], None] | None = None,
    on_backoff: BackoffNotifier | None = None,
    label: str = "llm_stream",
) -> AsyncIterator[Any]:
    """节点级 LLM 流式调用封装：可重试错误按梯次间隔重拉，并通过 on_retry 通知调用方重置已输出缓冲。"""
    total = resolve_max_attempts(max_attempts)
    for attempt in range(1, total + 1):
        if attempt > 1 and on_retry is not None:
            on_retry(attempt)
        try:
            async for chunk in llm.astream(messages):
                yield chunk
            return
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            if attempt >= total or not is_retryable_llm_error(exc):
                raise
            delay = compute_backoff_sec(exc, attempt)
            logger.warning(
                "%s retryable stream error (attempt %d/%d), retrying in %.2fs: %s",
                label,
                attempt,
                total,
                delay,
                str(exc)[:200],
            )
            _notify_backoff(on_backoff, attempt + 1, total, delay, exc)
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
    else:
        extra_body = resolve_thinking_extra_body(cfg)
        if extra_body:
            kwargs["extra_body"] = extra_body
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
