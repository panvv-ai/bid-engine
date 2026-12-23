"""评标 / 问标工具集定义与执行（严格区分只读工具与 HITL 写工具）。"""

from __future__ import annotations

import asyncio
import json
import logging
from dataclasses import dataclass
from datetime import date
from typing import Any, Literal, Optional

from langchain_core.tools import StructuredTool
from langgraph.store.base import BaseStore
from psycopg_pool import AsyncConnectionPool
from pydantic import BaseModel, Field

from app.core.models import EmbeddingConfig, LLMConfig
from app.graphs.ask.memory import upsert_memory
from app.graphs.ask.state import Citation, PendingAction
from app.indexing.hybrid_search import hybrid_search_materials, list_user_materials_by_type
from app.indexing.tender_blocks import (
    hybrid_search_tender_blocks,
    list_tender_clauses_and_risks,
)
from app.tools.go_client import GoInternalClient

logger = logging.getLogger(__name__)

PER_TOOL_TIMEOUT_SEC = 10.0
WRITE_ACTION_TIMEOUT_SEC = 15.0

WRITE_TOOL_NAMES = frozenset(
    {
        "add_analysis_follow",
        "create_bid_from_blueprint",
        "trigger_intel_parse",
    }
)


@dataclass
class AskRuntimeDeps:
    pool: AsyncConnectionPool
    store: Optional[BaseStore]
    llm_config: LLMConfig
    embedding_config: Optional[EmbeddingConfig]
    go_client: GoInternalClient


# ================================================================
# 工具入参 Schema（仅暴露业务检索/操作参数，绝不暴露 user_id / company_id / project_id）
# ================================================================


class SearchTenderBlocksArgs(BaseModel):
    query: str = Field(description="检索关键词或自然语言问题，例如“付款方式”“资格要求”“质保期”“某设备技术参数”")
    chapter_title: str = Field(default="", description="可选：限定章节标题关键词")
    block_type: Literal["", "text", "clause", "risk"] = Field(
        default="", description="可选：限定块类型（text 正文 / clause 条款 / risk 风险，留空查全部）"
    )
    top_k: int = Field(default=8, ge=1, le=15, description="返回条数，默认 8")


class SearchMaterialsArgs(BaseModel):
    query: str = Field(description="要核对的资质证书、行业许可、同类项目业绩、核心人员证书/社保或产品设备/软著检测报告关键词")
    material_type: Literal["", "qualification", "performance", "personnel", "product", "template"] = Field(
        default="",
        description="素材分类：qualification 企业资质 / performance 企业业绩 / personnel 核心人员 / product 产品与知产 / template 标书模板，留空查全部",
    )
    valid_only: bool = Field(
        default=False,
        description="是否仅返回未过期素材。做 Go/No-Go 评审时建议传 false，以便明确检出已过期资质并给出缺口警告！",
    )
    min_contract_amount: Optional[float] = Field(
        default=None, description="可选：最低合同金额过滤（单位：元）；做差距排查时建议留空以便看到金额不足的业绩"
    )
    top_k: int = Field(default=10, ge=1, le=20, description="返回条数，默认 10")


class GetTenderTableArgs(BaseModel):
    table_id: int = Field(default=0, description="指定原表 ID；传 0 时按 keyword 搜索或列出当前招标书全部原表目录")
    keyword: str = Field(default="", description="按表题或内容关键词筛选原表，例如“评分”“清单”“参数”")


class GetIntelNoticeArgs(BaseModel):
    include_attachments: bool = Field(default=True, description="是否附带公告附件链接清单")


class SaveBidPreferenceArgs(BaseModel):
    content: str = Field(description="要长期记住的投标规则、拒投红线、主营行业或回答偏好，例如“预算低于 50 万的项目直接提示不投”")
    category: Literal["redline", "industry", "preference", "company_profile"] = Field(
        default="redline", description="分类：redline 拒投红线 / industry 主营行业 / preference 回答偏好 / company_profile 企业画像"
    )


class AddAnalysisFollowArgs(BaseModel):
    title: str = Field(description="关注点标题（简明扼要，建议不超过 60 字）")
    content: str = Field(default="", description="关注点详细说明或原文摘录")
    remark: str = Field(default="", description="售前跟进备注，例如“需商务确认是否可接受垫资”")
    target_type: Literal["custom", "field", "clause"] = Field(
        default="custom", description="关注类型：自定义文本关注点传 custom，关联已有字段/条款传 field 或 clause"
    )
    target_id: int = Field(default=0, description="当 target_type 为 field/clause 时传对应记录 ID；custom 传 0")


class CreateBidFromBlueprintArgs(BaseModel):
    confirm_note: str = Field(default="", description="创建标书项目的原因或说明，供用户确认")


class TriggerIntelParseArgs(BaseModel):
    project_name: str = Field(default="", description="拟创建的招标解析项目名称，默认使用公告标题")
    note: str = Field(default="", description="评标结论简述或下一步准备提醒")


def _noop(**kwargs: Any) -> str:
    return json.dumps(kwargs, ensure_ascii=False)


def build_bound_tools(
    *,
    intent: str,
    scope_type: str,
    scope_id: int,
) -> list[StructuredTool]:
    """按 intent 与 scope_type 精确裁剪工具面，减少无效工具调用。"""
    t_tender_blocks = StructuredTool.from_function(
        func=_noop,
        name="hybrid_search_tender_blocks",
        description="对当前已解析招标书执行语义+关键词混合检索，返回正文块、条款、风险及精确页码（用于 [P.x] 溯源）。",
        args_schema=SearchTenderBlocksArgs,
    )
    t_materials = StructuredTool.from_function(
        func=_noop,
        name="hybrid_search_materials",
        description="检索当前账号素材库中的企业资质（含有效期/过期标记）与历史业绩（含合同额），用于标前 Go/No-Go 核对与差距分析。",
        args_schema=SearchMaterialsArgs,
    )
    t_tender_table = StructuredTool.from_function(
        func=_noop,
        name="get_tender_table",
        description="读取当前招标解析项目提取的完整二维原表（评分标准表、设备清单表、技术参数表等）。",
        args_schema=GetTenderTableArgs,
    )
    t_intel_notice = StructuredTool.from_function(
        func=_noop,
        name="get_intel_notice",
        description="读取当前招标情报公告的完整正文、预算、截止时间、采购人及附件链接。",
        args_schema=GetIntelNoticeArgs,
    )
    t_save_memory = StructuredTool.from_function(
        func=_noop,
        name="save_bid_preference",
        description="当用户明确提出跨项目规则、公司主营行业、拒投红线或回答偏好时调用，持久化到长期记忆中。",
        args_schema=SaveBidPreferenceArgs,
    )
    t_add_follow = StructuredTool.from_function(
        func=_noop,
        name="add_analysis_follow",
        description="【需用户确认】为当前招标解析项目添加一条关注点（支持自定义关注点或关联条款/字段）。",
        args_schema=AddAnalysisFollowArgs,
    )
    t_create_bid = StructuredTool.from_function(
        func=_noop,
        name="create_bid_from_blueprint",
        description="【需用户确认】按当前招标解析项目的标书蓝图，一键创建投标文件生成项目。",
        args_schema=CreateBidFromBlueprintArgs,
    )
    t_intel_parse = StructuredTool.from_function(
        func=_noop,
        name="trigger_intel_parse",
        description="【需用户确认】从当前招标情报公告生成预填参数并引导转入招标解析工作台上传正式招标文件。",
        args_schema=TriggerIntelParseArgs,
    )

    tools: list[StructuredTool] = []
    if scope_type == "analysis" and scope_id > 0:
        tools.extend([t_tender_blocks, t_tender_table])
    elif scope_type == "intel" and scope_id > 0:
        tools.append(t_intel_notice)

    if intent in ("go_nogo", "workspace_action") or scope_type == "global":
        tools.append(t_materials)
    elif scope_type == "analysis":
        # doc_qa 时若用户顺带问我司是否有相关资质也可查素材库
        tools.append(t_materials)

    tools.append(t_save_memory)

    if intent == "workspace_action" or intent == "go_nogo":
        if scope_type == "analysis" and scope_id > 0:
            tools.extend([t_add_follow, t_create_bid])
        elif scope_type == "intel" and scope_id > 0:
            tools.append(t_intel_parse)

    # 去重保序
    seen: set[str] = set()
    unique_tools: list[StructuredTool] = []
    for t in tools:
        if t.name not in seen:
            seen.add(t.name)
            unique_tools.append(t)
    return unique_tools


def describe_tool_status(tool_name: str, args: dict[str, Any]) -> str:
    """生成前端实时展示的中文工具执行状态文案。"""
    if tool_name == "hybrid_search_tender_blocks":
        q = str(args.get("query") or "")[:30]
        return f"正在检索招标书原文“{q}”..." if q else "正在检索招标书原文条款..."
    if tool_name == "hybrid_search_materials":
        mt = args.get("material_type")
        label = {"qualification": "企业资质", "performance": "企业业绩", "template": "文档模板"}.get(
            str(mt or ""), "企业资质与历史业绩"
        )
        return f"正在核对素材库中的{label}..."
    if tool_name == "get_tender_table":
        kw = str(args.get("keyword") or "")[:20]
        return f"正在读取招标书原表“{kw}”..." if kw else "正在读取招标书二维原表..."
    if tool_name == "get_intel_notice":
        return "正在读取招标公告完整正文与附件信息..."
    if tool_name == "save_bid_preference":
        return "正在保存您的长期投标规则与偏好..."
    if tool_name == "add_analysis_follow":
        return "正在准备添加解析关注点..."
    if tool_name == "create_bid_from_blueprint":
        return "正在准备按蓝图创建标书项目..."
    if tool_name == "trigger_intel_parse":
        return "正在准备转入招标解析工作台..."
    return f"正在调用工具 {tool_name}..."


def build_pending_action(
    tool_call_id: str,
    tool_name: str,
    args: dict[str, Any],
    *,
    scope_type: str,
    scope_id: int,
    project_brief: Optional[dict[str, Any]] = None,
) -> PendingAction:
    """将写工具调用封装为面向售前用户的中文二次确认卡片。"""
    brief = project_brief or {}
    clean_args = dict(args or {})

    if tool_name == "add_analysis_follow":
        title = str(clean_args.get("title") or "自定义关注点").strip()
        clean_args["title"] = title
        clean_args.setdefault("target_type", "custom")
        clean_args.setdefault("target_id", 0)
        clean_args.setdefault("content", "")
        clean_args.setdefault("remark", "")
        return {
            "tool_call_id": tool_call_id,
            "tool_name": "add_analysis_follow",
            "title": "添加招标解析关注点",
            "summary": f"将为当前解析项目新增关注点“{title}”，可在“我的关注”中随时查看与跟进。",
            "args": clean_args,
        }

    if tool_name == "create_bid_from_blueprint":
        proj_name = str(brief.get("name") or f"解析项目 #{scope_id}")
        clean_args.setdefault("confirm_note", "")
        return {
            "tool_call_id": tool_call_id,
            "tool_name": "create_bid_from_blueprint",
            "title": "按蓝图创建投标书项目",
            "summary": f"将基于“{proj_name}”已生成的标书蓝图，一键创建对应的投标文件生成项目（进入大纲确认阶段）。",
            "args": clean_args,
        }

    # trigger_intel_parse
    notice_title = str(clean_args.get("project_name") or brief.get("title") or f"招标公告 #{scope_id}").strip()
    clean_args["project_name"] = notice_title
    clean_args.setdefault("note", "")
    return {
        "tool_call_id": tool_call_id,
        "tool_name": "trigger_intel_parse",
        "title": "转入招标解析工作台",
        "summary": f"将预填项目名称“{notice_title}”与公告来源信息，生成招标解析直达入口，供您上传正式招标文件后启动解析。",
        "args": clean_args,
    }


def _format_material_line(mat: dict[str, Any], today: date) -> tuple[str, Citation]:
    mtype = str(mat.get("material_type") or "")
    mtype_cn = {"qualification": "企业资质", "performance": "企业业绩", "template": "文档模板"}.get(mtype, mtype)
    mid = int(mat.get("material_id") or 0)
    name = str(mat.get("name") or f"素材#{mid}").strip()
    desc = str(mat.get("description") or "").strip()
    ocr = str(mat.get("ocr_text") or "").strip()
    valid_to = mat.get("valid_to")
    amount = mat.get("contract_amount")

    status_flags: list[str] = []
    expired = False
    if valid_to:
        try:
            vt_date = date.fromisoformat(str(valid_to)[:10])
            if vt_date < today:
                expired = True
                status_flags.append(f"有效期至 {vt_date.isoformat()}【已过期！不满足有效资质要求】")
            else:
                days_left = (vt_date - today).days
                if days_left <= 30:
                    status_flags.append(f"有效期至 {vt_date.isoformat()}（即将于 {days_left} 天后到期，注意续期风险）")
                else:
                    status_flags.append(f"有效期至 {vt_date.isoformat()}（有效）")
        except Exception:
            status_flags.append(f"有效期字段：{valid_to}")
    elif mtype == "qualification":
        status_flags.append("有效期：未填写或长期有效（建议核实原件）")

    if amount is not None:
        wan = float(amount) / 10000.0
        status_flags.append(f"合同金额：{float(amount):,.2f} 元（约 {wan:,.2f} 万元）")
    elif mtype == "performance":
        status_flags.append("合同金额：未填写结构化金额")

    structured = mat.get("structured_json") or {}
    if isinstance(structured, dict) and structured:
        brief_kv = []
        for k, v in list(structured.items())[:8]:
            if v is not None and str(v).strip():
                brief_kv.append(f"{k}={str(v)[:60]}")
        if brief_kv:
            status_flags.append("结构化属性：" + "；".join(brief_kv))

    snippet_parts = [p for p in [desc[:160], ocr[:220]] if p]
    snippet = " | ".join(snippet_parts)[:160]
    line = (
        f"- [{mtype_cn}] 名称：{name}（ID={mid}）\n"
        f"  核心校验：{'；'.join(status_flags)}\n"
        f"  摘要内容：{(desc[:240] + ' ' + ocr[:320]).strip() or '无文本摘要'}"
    )
    cit: Citation = {
        "ref_id": f"素材:{name}",
        "source_type": "company_material",
        "target_id": mid,
        "page_no": None,
        "title": name,
        "snippet": snippet or ("；".join(status_flags))[:160],
        "meta": {
            "material_type": mtype,
            "valid_to": valid_to,
            "expired": expired,
            "contract_amount": amount,
        },
    }
    return line, cit


async def execute_read_tool(
    tool_name: str,
    args: dict[str, Any],
    *,
    deps: AskRuntimeDeps,
    user_id: int,
    company_id: int,
    scope_type: str,
    scope_id: int,
) -> tuple[str, list[Citation], Optional[dict[str, Any]]]:
    """执行只读工具（含 10s 硬超时），返回 (tool_output_text, citations, saved_memory)。"""
    async def _run() -> tuple[str, list[Citation], Optional[dict[str, Any]]]:
        citations: list[Citation] = []
        if tool_name == "hybrid_search_tender_blocks":
            if scope_type != "analysis" or scope_id <= 0:
                return "当前会话未绑定具体的招标解析项目，无法检索招标书原文块。", [], None
            query = str(args.get("query") or "").strip()
            chapter_title = str(args.get("chapter_title") or "").strip() or None
            block_type = str(args.get("block_type") or "").strip() or None
            top_k = int(args.get("top_k") or 8)
            hits = await hybrid_search_tender_blocks(
                deps.pool,
                project_id=scope_id,
                query=query,
                embedding_cfg=deps.embedding_config,
                chapter_title=chapter_title,
                block_type=block_type,
                top_k=max(1, min(top_k, 15)),
            )
            if not hits:
                # 兜底：若是查资格/风险/条款，补充拉取核心条款与风险块
                fallback_rows = await list_tender_clauses_and_risks(
                    deps.pool, project_id=scope_id, limit=12
                )
                if not fallback_rows:
                    return "未在招标书向量索引中检索到匹配内容（可能该招标解析项目尚未完成索引同步，或原文档不含该条款）。", [], None
                lines = ["未精准命中该关键词，以下为当前招标书核心条款与风险摘录供参考："]
                for row in fallback_rows[:8]:
                    pno = int(row.get("page_no") or 0)
                    p_tag = f"[P.{pno}]" if pno > 0 else "[无页码]"
                    lines.append(
                        f"- {p_tag} ({row.get('block_type')}) {row.get('chapter_title')}: {str(row.get('content') or '')[:420]}"
                    )
                    if pno > 0:
                        citations.append(
                            {
                                "ref_id": f"P{pno}",
                                "source_type": "tender_clause" if row.get("block_type") == "clause" else "tender_page",
                                "target_id": int(row.get("block_id") or 0),
                                "page_no": pno,
                                "title": str(row.get("chapter_title") or f"第 {pno} 页"),
                                "snippet": str(row.get("content") or "")[:160],
                            }
                        )
                return "\n".join(lines), citations, None

            lines = [f"共命中 {len(hits)} 条招标书原文块（引用时请使用 [P.页码]）："]
            for h in hits:
                p_tag = f"[P.{h.page_no}]" if h.page_no > 0 else "[无页码]"
                type_label = {"text": "正文", "clause": "条款", "risk": "风险"}.get(h.block_type, h.block_type)
                imp = f"/{h.importance}" if h.importance else ""
                chap = f" 章节：{h.chapter_title}" if h.chapter_title else ""
                lines.append(
                    f"- {p_tag}（{type_label}{imp}{chap}）\n  原文：{h.content[:800]}"
                )
                if h.page_no > 0:
                    citations.append(
                        {
                            "ref_id": f"P{h.page_no}",
                            "source_type": "tender_clause" if h.block_type == "clause" else "tender_page",
                            "target_id": h.block_id,
                            "page_no": h.page_no,
                            "title": h.chapter_title or f"招标书第 {h.page_no} 页",
                            "snippet": h.content[:160],
                        }
                    )
            return "\n".join(lines), citations, None

        if tool_name == "hybrid_search_materials":
            query = str(args.get("query") or "").strip()
            mtype = str(args.get("material_type") or "").strip() or None
            valid_only = bool(args.get("valid_only", False))
            min_amt = args.get("min_contract_amount")
            min_amt_val = float(min_amt) if min_amt is not None else None
            top_k = max(1, min(int(args.get("top_k") or 10), 20))

            hits = await hybrid_search_materials(
                deps.pool,
                user_id=user_id,
                query=query or "资质 业绩",
                embedding_cfg=deps.embedding_config,
                material_type=mtype,
                valid_only=valid_only,
                min_contract_amount=min_amt_val,
                top_k=top_k,
            )
            seen_keys: set[tuple[str, int]] = set()
            merged_mats: list[dict[str, Any]] = []
            for h in hits:
                d = h.model_dump()
                k = (str(d["material_type"]), int(d["material_id"]))
                if k not in seen_keys:
                    seen_keys.add(k)
                    merged_mats.append(d)

            # Go/No-Go 完整性保障：如果未限制 min_contract_amount 且非仅看有效，补充拉取该类其余素材（上限 20 条），防止过期资质或低金额业绩因语义分低被漏检
            if not valid_only and min_amt_val is None and len(merged_mats) < 12:
                extra = await list_user_materials_by_type(
                    deps.pool,
                    user_id=user_id,
                    material_type=mtype,
                    limit=20,
                )
                for item in extra:
                    k = (str(item["material_type"]), int(item["material_id"]))
                    if k not in seen_keys:
                        seen_keys.add(k)
                        merged_mats.append(item)
                    if len(merged_mats) >= 20:
                        break

            if not merged_mats:
                return (
                    "当前账号素材库索引中未检索到任何匹配素材（可能尚未上传对应企业资质/业绩，或尚未构建向量索引）。"
                    "请明确将其判定为“缺口/待补充”，切勿编造。",
                    [],
                    None,
                )

            today = date.today()
            lines = [
                f"当前日期：{today.isoformat()}。共检索到 {len(merged_mats)} 条企业/个人素材（引用时请使用 [素材:名称]）："
            ]
            for mat in merged_mats:
                line, cit = _format_material_line(mat, today)
                lines.append(line)
                citations.append(cit)
            return "\n".join(lines), citations, None

        if tool_name == "get_tender_table":
            if scope_type != "analysis" or scope_id <= 0:
                return "当前会话未绑定具体的招标解析项目，无法读取招标原表。", [], None
            params: dict[str, Any] = {"project_id": scope_id}
            table_id = int(args.get("table_id") or 0)
            keyword = str(args.get("keyword") or "").strip()
            if table_id > 0:
                params["table_id"] = table_id
            if keyword:
                params["keyword"] = keyword
            resp = await deps.go_client.get(
                "/internal/agent/ask/tender/tables",
                company_id=company_id,
                user_id=user_id,
                params=params,
            )
            data = resp.get("data") or {}
            tables = data.get("tables") or []
            if not tables:
                return "未在当前招标解析项目中找到匹配的原表。", [], None

            lines = [f"共读取到 {len(tables)} 张招标书原表："]
            for tb in tables[:5]:
                tid = int(tb.get("id") or 0)
                caption = str(tb.get("caption") or tb.get("table_ref") or f"原表#{tid}")
                p_start = int(tb.get("page_start") or 0)
                p_end = int(tb.get("page_end") or p_start)
                p_desc = f"[P.{p_start}]" if p_start > 0 else "[无页码]"
                if p_end > p_start:
                    p_desc = f"[P.{p_start}-{p_end}]"
                md = str(tb.get("markdown") or "").strip()
                lines.append(f"### 表 ID={tid} {caption} {p_desc}\n{md[:2200]}")
                citations.append(
                    {
                        "ref_id": f"P{p_start}" if p_start > 0 else f"T{tid}",
                        "source_type": "tender_table",
                        "target_id": tid,
                        "page_no": p_start if p_start > 0 else None,
                        "title": caption,
                        "snippet": md[:160],
                    }
                )
            return "\n\n".join(lines), citations, None

        if tool_name == "get_intel_notice":
            if scope_type != "intel" or scope_id <= 0:
                return "当前会话未绑定具体的招标情报公告。", [], None
            resp = await deps.go_client.get(
                "/internal/agent/ask/intel/notice",
                company_id=company_id,
                user_id=user_id,
                params={"notice_id": scope_id},
            )
            notice = resp.get("data") or {}
            if not notice:
                return "未找到该招标公告详情。", [], None

            title = str(notice.get("title") or "")
            body = str(notice.get("body_markdown") or notice.get("body_text") or "").strip()
            attachments = notice.get("attachments") or []
            att_lines = []
            for a in attachments[:10]:
                if isinstance(a, dict):
                    att_lines.append(f"- {a.get('name') or '附件'}: {a.get('url') or ''}")
            meta_lines = [
                f"公告标题：{title}",
                f"采购人：{notice.get('publisher') or '未标注'}",
                f"代理机构：{notice.get('agency') or '未标注'}",
                f"预算：{notice.get('budget_text') or '未公示'}",
                f"地区：{notice.get('region') or '未标注'}",
                f"发布时间：{notice.get('publish_date') or '未标注'}",
                f"投标截止：{notice.get('deadline_at') or '未标注'}",
                f"项目编号：{notice.get('project_code') or '未标注'}",
                f"原文链接：{notice.get('url') or ''}",
            ]
            if att_lines:
                meta_lines.append("附件链接：\n" + "\n".join(att_lines))
            meta_lines.append("\n公告正文：\n" + (body[:7000] or "（未采集到正文内容）"))
            citations.append(
                {
                    "ref_id": "公告",
                    "source_type": "intel_notice",
                    "target_id": scope_id,
                    "page_no": None,
                    "title": title or f"招标公告 #{scope_id}",
                    "snippet": body[:160] or title[:160],
                    "meta": {"url": notice.get("url") or ""},
                }
            )
            return "\n".join(meta_lines), citations, None

        if tool_name == "save_bid_preference":
            content = str(args.get("content") or "").strip()
            category = str(args.get("category") or "redline").strip()
            saved = await upsert_memory(
                deps.store,
                user_id=user_id,
                company_id=company_id,
                content=content,
                category=category,
            )
            if saved is None:
                return "长期记忆服务暂不可用，未能保存该规则。", [], None
            return f"已记住并保存到您的长期投标偏好中：[{saved['category_label']}] {saved['content']}（后续新会话将自动生效）", [], saved

        return f"未知只读工具：{tool_name}", [], None

    try:
        return await asyncio.wait_for(_run(), timeout=PER_TOOL_TIMEOUT_SEC)
    except asyncio.TimeoutError:
        logger.warning("ask read tool timeout tool=%s scope=%s:%s", tool_name, scope_type, scope_id)
        return f"工具 {tool_name} 执行超时（超过 {int(PER_TOOL_TIMEOUT_SEC)} 秒），请基于已有线索或换个关键词重试。", [], None
    except Exception as exc:
        logger.warning("ask read tool error tool=%s err=%s", tool_name, exc)
        return f"工具 {tool_name} 调用失败：{exc}", [], None


async def execute_write_action(
    tool_name: str,
    args: dict[str, Any],
    *,
    deps: AskRuntimeDeps,
    user_id: int,
    company_id: int,
    scope_type: str,
    scope_id: int,
) -> dict[str, Any]:
    """在用户确认后回调 Go /internal/agent/ask/action/* 执行受控写操作。"""
    async def _run() -> dict[str, Any]:
        if tool_name == "add_analysis_follow":
            if scope_type != "analysis" or scope_id <= 0:
                return {"ok": False, "message": "当前会话未关联招标解析项目，无法添加关注点。"}
            payload = {
                "project_id": scope_id,
                "target_type": str(args.get("target_type") or "custom"),
                "target_id": int(args.get("target_id") or 0),
                "title": str(args.get("title") or "").strip(),
                "content": str(args.get("content") or "").strip(),
                "remark": str(args.get("remark") or "").strip(),
            }
            return await deps.go_client.post(
                "/internal/agent/ask/action/add-follow",
                company_id=company_id,
                user_id=user_id,
                json_body=payload,
            )

        if tool_name == "create_bid_from_blueprint":
            if scope_type != "analysis" or scope_id <= 0:
                return {"ok": False, "message": "当前会话未关联招标解析项目，无法按蓝图创建标书。"}
            payload = {
                "project_id": scope_id,
                "confirm_note": str(args.get("confirm_note") or "").strip(),
            }
            return await deps.go_client.post(
                "/internal/agent/ask/action/create-bid",
                company_id=company_id,
                user_id=user_id,
                json_body=payload,
            )

        if tool_name == "trigger_intel_parse":
            if scope_type != "intel" or scope_id <= 0:
                return {"ok": False, "message": "当前会话未关联招标情报公告，无法生成解析入口。"}
            payload = {
                "notice_id": scope_id,
                "project_name": str(args.get("project_name") or "").strip(),
                "note": str(args.get("note") or "").strip(),
            }
            return await deps.go_client.post(
                "/internal/agent/ask/action/intel-parse",
                company_id=company_id,
                user_id=user_id,
                json_body=payload,
            )

        return {"ok": False, "message": f"不支持的写操作工具：{tool_name}"}

    try:
        return await asyncio.wait_for(_run(), timeout=WRITE_ACTION_TIMEOUT_SEC)
    except asyncio.TimeoutError:
        return {"ok": False, "message": f"操作 {tool_name} 执行超时，请稍后重试。"}
    except Exception as exc:
        logger.warning("ask write action error tool=%s err=%s", tool_name, exc)
        return {"ok": False, "message": f"操作执行失败：{exc}"}
