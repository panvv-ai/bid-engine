# 标擎 AI 编排服务（bid-agent）镜像
#
# 职责：承载 LangGraph 编排图（审标 / 评标问标 / 写标）与 pgvector 混合检索。
# 与 Go 业务后端通过 HTTP/SSE + X-Internal-Token 通信，独占 agent-postgres 存储。
# 避免 apt-get 依赖，使用 Python 标准库执行 HEALTHCHECK，加快离线/受限网络构建速度。

FROM python:3.11-slim

LABEL org.opencontainers.image.title="bid-agent" \
      org.opencontainers.image.description="标擎 · LangGraph AI 编排与向量检索服务" \
      org.opencontainers.image.version="v1"

WORKDIR /service

ENV TZ=Asia/Shanghai
ENV PYTHONUNBUFFERED=1
ENV PYTHONDONTWRITEBYTECODE=1
ENV PORT=5012

ARG PIP_INDEX_URL=""

COPY requirements.txt ./
RUN if [ -n "$PIP_INDEX_URL" ]; then \
        pip install --no-cache-dir -i "$PIP_INDEX_URL" -r requirements.txt; \
    else \
        pip install --no-cache-dir -r requirements.txt; \
    fi

COPY app ./app
COPY tests ./tests

EXPOSE 5012

HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://localhost:5012/healthz', timeout=4)" || exit 1

CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "5012"]
