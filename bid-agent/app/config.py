"""bid-agent 全局环境配置。"""

from functools import lru_cache
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(
        env_file=".env",
        env_file_encoding="utf-8",
        extra="ignore",
    )

    port: int = 5012
    log_level: str = "INFO"

    # agent-postgres 连接串（LangGraph Checkpointer / Store / pgvector 独占库）
    agent_pg_dsn: str = "postgresql://bidagent:bidagent123@127.0.0.1:5432/bid_agent"
    pg_pool_min_size: int = 2
    pg_pool_max_size: int = 16

    # Go <-> bid-agent 内部服务通信密钥（必须非空；未配置时拒绝内部业务请求）
    internal_token: str = "bid-engine-local-agent-token"

    # Go 内部回调根地址（容器模式通常为 http://host.docker.internal:1022 或 :8081）
    go_internal_base_url: str = "http://host.docker.internal:1022"
    go_internal_timeout_sec: float = 30.0

    # Embedding 批量请求参数
    embedding_batch_size: int = 16
    embedding_timeout_sec: float = 60.0

    # 写标链路 LLM 调用失败自动重试：首发之外的重试次数 + 梯次重试间隔（秒，逗号分隔，超出部分沿用最后一档）
    llm_retry_max_retries: int = 3
    llm_retry_delays_sec: str = "5,15,30"
    # 部分模型网关在限流/并发超限/IP 频控时返回 403，默认按可重试处理；确认仅为鉴权问题时可关闭以快速失败
    llm_retry_on_forbidden: bool = True

    # Langfuse 可选观测（留空则平滑降级为空操作）
    langfuse_enabled: bool = False
    langfuse_public_key: str = ""
    langfuse_secret_key: str = ""
    langfuse_host: str = "http://langfuse:3000"


@lru_cache(maxsize=1)
def get_settings() -> Settings:
    return Settings()
