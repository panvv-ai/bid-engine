"""审标 Agent 5 个核心取证工具与运行时依赖容器。"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import date
from typing import Any, Callable, Optional

from langchain_core.tools import StructuredTool
from pydantic import BaseModel, Field

from app.core.models import EmbeddingConfig, LLMConfig
from app.graphs.review.state import EvidencePage
from app.indexing.bid_pages import (
    get_bid_toc_pages,
    hybrid_search_bid_pages,
    read_bid_pages_range,
)
from app.indexing.hybrid_search import hybrid_search_materials
from app.tools.go_client import GoInternalClient


@dataclass
class ReviewRuntimeDeps:
    """不可序列化的运行时依赖（通过 config['configurable']['deps'] 注入，不进入 Checkpointer）。"""

    pool: Any  # AsyncConnectionPool
    llm_config: LLMConfig
    embedding_config: EmbeddingConfig
    go_client: GoInternalClient
    # 可选测试注入覆盖
    chat_model_factory: Optional[Callable[[LLMConfig], Any]] = None


class HybridSearchBidPagesArgs(BaseModel):
    query: str = Field(description="要在投标文件中检索的关键词或语义描述，可换同义词重试")
    top_k: int = Field(default=6, ge=1, le=10, description="返回候选页数量，默认 6")


class GetBidTocArgs(BaseModel):
    pass


class ReadBidPagesArgs(BaseModel):
    file_id: int = Field(default=0, description="投标文件 ID（不确定时传 0）")
    start_page: int = Field(ge=1, description="起始页码（从 1 开始）")
    end_page: int = Field(ge=1, description="结束页码（单次最多连续读取 5 页）")


class SearchCompanyMaterialsArgs(BaseModel):
    query: str = Field(description="要核验的资质名称、证书编号、业绩项目名、核心人员职称/社保或产品设备/软著检测报告关键词")
    material_type: str = Field(
        default="",
        description="素材类型过滤：qualification（企业资质）/ performance（企业业绩）/ personnel（核心人员）/ product（产品与知产）/ template（标书模板），留空查全部",
    )


class ReadTenderClauseArgs(BaseModel):
    item_id: int = Field(ge=1, description="审核清单项 ID")


class QueryFactLedgerArgs(BaseModel):
    fact_category: str = Field(
        default="",
        description="事实类别过滤：identity/price/schedule/warranty/validity/team/deviation/external_entity，留空查全部",
    )
    fact_key: str = Field(
        default="",
        description="可选规范化字段键过滤，如 delivery_period、warranty_period、project_manager、bid_total_price",
    )


@dataclass
class ToolBundle:
    tools: list[StructuredTool]
    executors: dict[str, Callable[..., Any]]


def build_review_tools(
    deps: ReviewRuntimeDeps,
    *,
    project_id: int,
    user_id: int,
    company_id: int,
) -> ToolBundle:
    """构造绑定租户与项目上下文的 5 个审标取证工具。"""

    async def _hybrid_search_bid_pages(query: str, top_k: int = 6) -> dict[str, Any]:
        hits = await hybrid_search_bid_pages(
            deps.pool,
            project_id=project_id,
            query=query,
            embedding_cfg=deps.embedding_config,
            top_k=min(max(1, top_k), 10),
        )
        pages: list[EvidencePage] = [
            {
                "file_id": h.file_id,
                "file_name": h.file_name,
                "page_no": h.page_no,
                "content": h.content,
                "source_tool": "hybrid_search",
            }
            for h in hits
        ]
        if not hits:
            text = f"未检索到与“{query}”相关的投标页，建议改写同义词或调用 get_bid_toc 查看目录。"
        else:
            lines = [f"共命中 {len(hits)} 页："]
            for h in hits:
                lines.append(
                    f"[file_id={h.file_id} {h.file_name} 第{h.page_no}页 score={h.score:.4f} dense={h.dense_score:.3f}]\n"
                    f"{h.content}"
                )
            text = "\n\n---\n\n".join(lines)
        return {"text": text, "pages": pages, "materials": []}

    async def _get_bid_toc() -> dict[str, Any]:
        rows = await get_bid_toc_pages(deps.pool, project_id=project_id, limit=8)
        pages: list[EvidencePage] = [
            {
                "file_id": r["file_id"],
                "file_name": r["file_name"],
                "page_no": r["page_no"],
                "content": r["content"],
                "source_tool": "toc_jump",
            }
            for r in rows
        ]
        if not rows:
            text = "未找到投标文件目录页，建议使用 hybrid_search_bid_pages 换词检索。"
        else:
            lines = ["投标文件目录/前序页如下："]
            for r in rows:
                lines.append(
                    f"[file_id={r['file_id']} {r['file_name']} 第{r['page_no']}页]\n{r['content']}"
                )
            text = "\n\n---\n\n".join(lines)
        return {"text": text, "pages": pages, "materials": []}

    async def _read_bid_pages(
        file_id: int = 0,
        start_page: int = 1,
        end_page: int = 1,
    ) -> dict[str, Any]:
        rows = await read_bid_pages_range(
            deps.pool,
            project_id=project_id,
            start_page=start_page,
            end_page=end_page,
            file_id=file_id if file_id > 0 else None,
        )
        pages: list[EvidencePage] = [
            {
                "file_id": r["file_id"],
                "file_name": r["file_name"],
                "page_no": r["page_no"],
                "content": r["content"],
                "source_tool": "page_read",
            }
            for r in rows
        ]
        if not rows:
            text = f"未找到第 {start_page}~{end_page} 页（file_id={file_id}）的内容，请检查页码范围。"
        else:
            lines = [f"已读取完整连续页（共 {len(rows)} 页）："]
            for r in rows:
                lines.append(
                    f"[file_id={r['file_id']} {r['file_name']} 第{r['page_no']}页]\n{r['content']}"
                )
            text = "\n\n---\n\n".join(lines)
        return {"text": text, "pages": pages, "materials": []}

    async def _search_company_materials(
        query: str,
        material_type: str = "",
    ) -> dict[str, Any]:
        mt = (material_type or "").strip().lower()
        if mt not in ("qualification", "performance", "personnel", "product", "template"):
            mt = ""
        hits = await hybrid_search_materials(
            deps.pool,
            user_id=user_id,
            query=query,
            embedding_cfg=deps.embedding_config,
            material_type=mt or None,
            top_k=5,
        )
        today = date.today()
        materials: list[dict[str, Any]] = []
        if not hits:
            text = f"企业素材库中未检索到与“{query}”相关的资质/业绩素材。"
        else:
            lines = [f"企业素材库命中 {len(hits)} 条（当前日期：{today.isoformat()}）："]
            for h in hits:
                expiry_note = ""
                if h.valid_to:
                    try:
                        exp = date.fromisoformat(h.valid_to[:10])
                        expiry_note = "（已过期！）" if exp < today else "（有效期内）"
                    except ValueError:
                        expiry_note = ""
                amt_note = (
                    f"{h.contract_amount:.2f} 元"
                    if h.contract_amount is not None
                    else "未记录"
                )
                fact = {
                    "material_id": h.material_id,
                    "material_type": h.material_type,
                    "name": h.name,
                    "description": h.description,
                    "valid_to": h.valid_to,
                    "expiry_note": expiry_note,
                    "contract_amount": h.contract_amount,
                    "structured_json": h.structured_json,
                    "ocr_excerpt": (h.ocr_text or "")[:1500],
                }
                materials.append(fact)
                lines.append(
                    f"- [material_id={h.material_id} 类型={h.material_type}] 名称：{h.name}\n"
                    f"  描述：{h.description or '无'}\n"
                    f"  有效期至：{h.valid_to or '未记录'}{expiry_note} | 合同金额：{amt_note}\n"
                    f"  结构化字段：{h.structured_json or {}}\n"
                    f"  OCR 摘要：{(h.ocr_text or '')[:1200]}"
                )
            text = "\n\n".join(lines)
        return {"text": text, "pages": [], "materials": materials}

    async def _read_tender_clause(item_id: int) -> dict[str, Any]:
        resp = await deps.go_client.get(
            "/internal/agent/review/tender-clause",
            company_id=company_id,
            user_id=user_id,
            params={"project_id": project_id, "item_id": item_id},
        )
        data = resp.get("data") if isinstance(resp, dict) else {}
        if not isinstance(data, dict):
            data = {}
        parts = []
        if data.get("title"):
            parts.append(f"检查项标题：{data['title']}")
        if data.get("requirement"):
            parts.append(f"完整判定口径：{data['requirement']}")
        if data.get("expected_evidence"):
            parts.append(f"期望证据：{data['expected_evidence']}")
        if data.get("tender_quote"):
            parts.append(
                f"招标原条款（P{data.get('tender_page', 0)}）：{data['tender_quote']}"
            )
        if data.get("full_page_content"):
            parts.append(
                f"招标对应完整页原文（{data.get('tender_file_name', '')} P{data.get('tender_page', 0)}）：\n"
                f"{data['full_page_content']}"
            )
        if data.get("matched_clauses"):
            parts.append("相关招标快照条款：\n" + "\n".join(data["matched_clauses"]))
        text = "\n\n".join(parts) if parts else "未查到更多招标原文信息。"
        return {"text": text, "pages": [], "materials": [], "tender_clause": text}

    async def _query_fact_ledger(
        fact_category: str = "",
        fact_key: str = "",
    ) -> dict[str, Any]:
        params: dict[str, Any] = {"project_id": project_id, "limit": 60}
        if fact_category.strip():
            params["fact_category"] = fact_category.strip()
        if fact_key.strip():
            params["fact_key"] = fact_key.strip()
        resp = await deps.go_client.get(
            "/internal/agent/review/fact-ledger",
            company_id=company_id,
            user_id=user_id,
            params=params,
        )
        data = resp.get("data") if isinstance(resp, dict) else {}
        items = data.get("items") if isinstance(data, dict) else []
        if not items:
            return {"text": "全书事实账本中暂无匹配记录，可继续使用 hybrid_search_bid_pages 检索。", "pages": [], "materials": []}
        lines = [f"全书事实账本命中 {len(items)} 条（可直接按页码调用 read_bid_pages 精读）："]
        for row in items[:40]:
            lines.append(
                f"- [{row.get('fact_category', '')}/{row.get('fact_key', '')}] P{row.get('page_no', 0)} ({row.get('file_name', '')}) "
                f"值={row.get('normalized_value') or row.get('raw_value', '')} | 章节={row.get('section_hint', '')} | 原文：{row.get('quote', '')}"
            )
        return {"text": "\n".join(lines), "pages": [], "materials": []}

    # 为 LLM bind_tools 构造工具声明（实际执行由 custom tool_node 走 executors 以采集完整页与素材）
    async def _noop(**kwargs: Any) -> str:
        return ""

    tools = [
        StructuredTool.from_function(
            coroutine=_noop,
            name="hybrid_search_bid_pages",
            description="在投标文件中执行向量语义+关键词混合检索，返回最相关的完整页原文。可改写同义词再次检索。",
            args_schema=HybridSearchBidPagesArgs,
        ),
        StructuredTool.from_function(
            coroutine=_noop,
            name="get_bid_toc",
            description="读取投标文件目录页（或前序页），用于快速定位附件、资格证明、业绩表、报价表等所在章节与页码。",
            args_schema=GetBidTocArgs,
        ),
        StructuredTool.from_function(
            coroutine=_noop,
            name="read_bid_pages",
            description="按页码区间连续读取完整未截断投标页（单次上限 5 页），专治交叉引用（如“详见附件三第185页”）与跨页续表。",
            args_schema=ReadBidPagesArgs,
        ),
        StructuredTool.from_function(
            coroutine=_noop,
            name="search_company_materials",
            description="查询企业素材库（资质证书、历史业绩、模板），交叉核验投标书中证书编号、资质有效期是否过期、合同金额是否真实达标。",
            args_schema=SearchCompanyMaterialsArgs,
        ),
        StructuredTool.from_function(
            coroutine=_noop,
            name="read_tender_clause",
            description="读取该检查项对应的完整招标文件条款、评分细则与原表全文（未截断）。",
            args_schema=ReadTenderClauseArgs,
        ),
        StructuredTool.from_function(
            coroutine=_noop,
            name="query_fact_ledger",
            description="0-Token 查询全书事实账本，直接获取报价、工期、质保期、项目经理、项目身份等关键实体在投标文件全书中的所有出现页码与原文摘要。",
            args_schema=QueryFactLedgerArgs,
        ),
    ]
    executors = {
        "hybrid_search_bid_pages": _hybrid_search_bid_pages,
        "get_bid_toc": _get_bid_toc,
        "read_bid_pages": _read_bid_pages,
        "search_company_materials": _search_company_materials,
        "read_tender_clause": _read_tender_clause,
        "query_fact_ledger": _query_fact_ledger,
    }
    return ToolBundle(tools=tools, executors=executors)
