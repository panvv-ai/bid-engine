"use client";

/* Hallmark · component: agent-trace-panel · genre: modern-minimal · theme: chakra-smart-bid (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (primary.700 on primary.50, success.700 on success.50, warning.700 on warning.50)
 * pre-emit critique: P5 H5 E5 S5 R5 V5
 */
import { useMemo, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Collapse,
  Flex,
  HStack,
  Icon,
  Spinner,
  Stack,
  Text,
  Tooltip,
  Wrap,
  WrapItem,
} from "@chakra-ui/react";
import {
  FiAlertTriangle,
  FiBookOpen,
  FiCheckCircle,
  FiChevronDown,
  FiChevronRight,
  FiCpu,
  FiDatabase,
  FiEdit3,
  FiFileText,
  FiImage,
  FiLayers,
  FiRotateCw,
  FiSearch,
  FiShield,
} from "react-icons/fi";
import type {
  AgentTraceClauseSummary,
  AgentTraceItem,
  AgentTraceMaterialSummary,
} from "@/service/bid-gen";

type Props = {
  traces: AgentTraceItem[];
  generating: boolean;
  projectStatus?: string;
  lastError?: string;
  completedChapterCount?: number;
  totalChapterCount?: number;
  onResumeFromBreakpoint?: () => void;
  expanded: boolean;
  onToggleExpand: () => void;
  activeOutlineId?: number;
  onJumpChapter?: (outlineId: number) => void;
};

const NODE_META: Record<
  string,
  { label: string; icon: React.ElementType; color: string }
> = {
  spec_planner: { label: "章节规划", icon: FiCpu, color: "primary.600" },
  evidence_hunter: { label: "证据检索", icon: FiSearch, color: "primary.600" },
  spec_gate: { label: "精写确认", icon: FiLayers, color: "gold.600" },
  writer: { label: "正文撰写", icon: FiEdit3, color: "primary.700" },
  critic: { label: "双层质检", icon: FiShield, color: "warning.600" },
  extract_claims: { label: "口径沉淀", icon: FiBookOpen, color: "success.600" },
};

const TOOL_LABELS: Record<string, string> = {
  hybrid_search_materials: "企业素材库混合检索",
  hybrid_search_tender_clauses: "招标条款库混合检索",
};

const MATERIAL_TYPE_LABELS: Record<string, string> = {
  qualification: "资质",
  performance: "业绩",
  template: "模板",
};

const CLAIM_CATEGORY_LABELS: Record<string, string> = {
  schedule: "工期",
  team: "团队",
  tech_stack: "架构",
  sla: "服务等级",
  price_term: "商务",
  other: "承诺",
};

function effectiveStepStatus(status: string, generating: boolean): string {
  if (!generating && status === "running") {
    return "interrupted";
  }
  return status;
}

function statusStyle(status: string) {
  switch (status) {
    case "running":
      return {
        label: "执行中",
        bg: "primary.50",
        color: "primary.700",
        border: "primary.200",
      };
    case "warning":
      return {
        label: "触发修订",
        bg: "warning.50",
        color: "warning.700",
        border: "warning.200",
      };
    case "error":
      return {
        label: "失败",
        bg: "error.50",
        color: "error.700",
        border: "error.200",
      };
    case "interrupted":
      return {
        label: "已中断",
        bg: "error.50",
        color: "error.700",
        border: "error.200",
      };
    case "cancelled":
      return {
        label: "已停止",
        bg: "neutral.100",
        color: "neutral.600",
        border: "neutral.200",
      };
    default:
      return {
        label: "已完成",
        bg: "success.50",
        color: "success.700",
        border: "success.200",
      };
  }
}

function StepDetailBlock({ item }: { item: AgentTraceItem }) {
  const detail = item.detail || {};
  const query = typeof detail.query === "string" ? detail.query : "";
  const materials = Array.isArray(detail.materials)
    ? (detail.materials as AgentTraceMaterialSummary[])
    : [];
  const clauses = Array.isArray(detail.clauses)
    ? (detail.clauses as AgentTraceClauseSummary[])
    : [];
  const points = Array.isArray(detail.points)
    ? (detail.points as Array<{ title?: string; detail?: string }>)
    : [];
  const scoringItems = Array.isArray(detail.scoring_items)
    ? (detail.scoring_items as Array<{
        ref?: string;
        item?: string;
        score?: string;
      }>)
    : [];
  const scoringCoverage = Array.isArray(detail.scoring_coverage)
    ? (detail.scoring_coverage as Array<{
        ref?: string;
        item?: string;
        status?: string;
        note?: string;
      }>)
    : [];
  const issues = Array.isArray(detail.issues)
    ? (detail.issues as Array<{
        severity?: string;
        detail?: string;
        fix_instruction?: string;
      }>)
    : [];
  const claims = Array.isArray(detail.claims)
    ? (detail.claims as Array<{ category?: string; statement?: string }>)
    : [];
  const extraInstruction =
    typeof detail.extra_instruction === "string"
      ? detail.extra_instruction
      : "";
  const errorDetail =
    typeof detail.error === "string" ? detail.error : "";

  const hasContent =
    Boolean(query) ||
    materials.length > 0 ||
    clauses.length > 0 ||
    points.length > 0 ||
    scoringItems.length > 0 ||
    scoringCoverage.length > 0 ||
    issues.length > 0 ||
    claims.length > 0 ||
    Boolean(extraInstruction) ||
    Boolean(errorDetail);

  if (!hasContent) return null;

  return (
    <Stack
      spacing={1.5}
      mt={1.5}
      pl={6}
      fontSize="xs"
      color="gray.600"
    >
      {/* 错误原因明细 */}
      {errorDetail && (
        <Box
          px={2.5}
          py={1.5}
          borderRadius="md"
          bg="error.50"
          border="1px solid"
          borderColor="error.200"
          color="error.700"
          fontSize="11px"
          overflowWrap="anywhere"
        >
          {errorDetail}
        </Box>
      )}
      {/* 工具调用指令与过滤条件 */}
      {query && (
        <Flex align="center" gap={1.5} flexWrap="wrap">
          <Badge
            bg="white"
            color="primary.700"
            border="1px solid"
            borderColor="primary.200"
            borderRadius="md"
            px={1.5}
            fontSize="10px"
            fontWeight="600"
            textTransform="none"
          >
            {TOOL_LABELS[item.toolName || ""] || item.toolName || "检索工具"}
          </Badge>
          <Text color="gray.700" fontWeight="500">
            查询词：{query}
          </Text>
          {detail.material_type && (
            <Badge
              bg="neutral.100"
              color="gray.600"
              borderRadius="sm"
              fontSize="10px"
              textTransform="none"
            >
              类型：{MATERIAL_TYPE_LABELS[String(detail.material_type)] || String(detail.material_type)}
            </Badge>
          )}
          {detail.valid_only === true && (
            <Badge
              bg="success.50"
              color="success.700"
              borderRadius="sm"
              fontSize="10px"
              textTransform="none"
            >
              仅有效期内资质
            </Badge>
          )}
          {detail.min_contract_amount != null &&
            Number(detail.min_contract_amount) > 0 && (
              <Badge
                bg="gold.50"
                color="primary.700"
                borderRadius="sm"
                fontSize="10px"
                textTransform="none"
              >
                合同额 ≥ {(Number(detail.min_contract_amount) / 10000).toFixed(0)} 万
              </Badge>
            )}
          {detail.importance && (
            <Badge
              bg="warning.50"
              color="warning.700"
              borderRadius="sm"
              fontSize="10px"
              textTransform="none"
            >
              重要度：{String(detail.importance)}
            </Badge>
          )}
        </Flex>
      )}

      {/* 认领评分项 */}
      {scoringItems.length > 0 && (
        <Wrap spacing={1.5}>
          {scoringItems.map((s, idx) => (
            <WrapItem key={`${s.ref || idx}`}>
              <Badge
                bg="primary.50"
                color="primary.700"
                border="1px solid"
                borderColor="primary.100"
                borderRadius="md"
                px={2}
                py={0.5}
                fontSize="11px"
                fontWeight="500"
                textTransform="none"
              >
                {s.ref} {s.item}
                {s.score ? `（${s.score}）` : ""}
              </Badge>
            </WrapItem>
          ))}
        </Wrap>
      )}

      {/* 规划写作要点 */}
      {points.length > 0 && (
        <Stack spacing={0.5}>
          {points.slice(0, 6).map((pt, idx) => (
            <Text key={idx} color="gray.600" noOfLines={1}>
              {idx + 1}.{" "}
              <Text as="span" fontWeight="600" color="gray.700">
                {pt.title}
              </Text>
              {pt.detail ? `：${pt.detail}` : ""}
            </Text>
          ))}
        </Stack>
      )}

      {/* 访问并用到的企业素材 */}
      {materials.length > 0 && (
        <Wrap spacing={1.5}>
          {materials.map((m, idx) => (
            <WrapItem key={`${m.material_id || idx}`}>
              <Tooltip
                label={[
                  m.name,
                  m.valid_to ? `有效期至 ${m.valid_to}` : "",
                  m.contract_amount != null
                    ? `合同额 ${(Number(m.contract_amount) / 10000).toFixed(1)} 万元`
                    : "",
                ]
                  .filter(Boolean)
                  .join(" · ")}
                hasArrow
                placement="top"
              >
                <Flex
                  align="center"
                  gap={1}
                  px={2}
                  py={0.5}
                  borderRadius="md"
                  bg="gold.50"
                  border="1px solid"
                  borderColor="gold.200"
                  color="gray.800"
                  fontSize="11px"
                >
                  <Icon as={FiDatabase} boxSize={3} color="gold.600" />
                  <Text fontWeight="600" color="primary.700">
                    {m.ref ? `${m.ref} ` : ""}
                    {MATERIAL_TYPE_LABELS[m.material_type || ""] || "素材"}
                  </Text>
                  <Text noOfLines={1} maxW="180px">
                    {m.name}
                  </Text>
                  {m.has_images && (
                    <Icon as={FiImage} boxSize={3} color="gold.600" />
                  )}
                </Flex>
              </Tooltip>
            </WrapItem>
          ))}
        </Wrap>
      )}

      {/* 召回的招标条款 */}
      {clauses.length > 0 && (
        <Wrap spacing={1.5}>
          {clauses.map((c, idx) => (
            <WrapItem key={`${c.ref || idx}`}>
              <Tooltip label={c.snippet || c.chapter_title} hasArrow placement="top">
                <Flex
                  align="center"
                  gap={1}
                  px={2}
                  py={0.5}
                  borderRadius="md"
                  bg="white"
                  border="1px solid"
                  borderColor="primary.200"
                  color="primary.700"
                  fontSize="11px"
                >
                  <Icon as={FiFileText} boxSize={3} />
                  <Text fontWeight="600">
                    {c.ref ? `${c.ref} ` : ""}
                    {c.page_no ? `P.${c.page_no}` : c.chapter_title || "招标条款"}
                  </Text>
                  {c.snippet && (
                    <Text color="gray.600" noOfLines={1} maxW="180px">
                      · {c.snippet}
                    </Text>
                  )}
                </Flex>
              </Tooltip>
            </WrapItem>
          ))}
        </Wrap>
      )}

      {/* 评分覆盖核验 */}
      {scoringCoverage.length > 0 && (
        <Wrap spacing={1.5}>
          {scoringCoverage.map((cov, idx) => {
            const ok = cov.status === "covered";
            return (
              <WrapItem key={`${cov.ref || idx}`}>
                <Tooltip label={cov.note || cov.item} hasArrow>
                  <Badge
                    bg={ok ? "success.50" : "warning.50"}
                    color={ok ? "success.700" : "warning.700"}
                    border="1px solid"
                    borderColor={ok ? "success.200" : "warning.200"}
                    borderRadius="md"
                    px={2}
                    py={0.5}
                    fontSize="11px"
                    textTransform="none"
                  >
                    {cov.ref} {cov.item} ·{" "}
                    {ok ? "已覆盖" : cov.status === "partial" ? "部分覆盖" : "待补强"}
                  </Badge>
                </Tooltip>
              </WrapItem>
            );
          })}
        </Wrap>
      )}

      {/* 质检缺陷与修订指令 */}
      {issues.length > 0 && (
        <Stack spacing={1}>
          {issues.slice(0, 4).map((iss, idx) => (
            <Box
              key={idx}
              px={2.5}
              py={1.5}
              borderRadius="md"
              bg={iss.severity === "blocker" ? "error.50" : "warning.50"}
              border="1px solid"
              borderColor={iss.severity === "blocker" ? "error.200" : "warning.200"}
            >
              <Text
                fontSize="11px"
                fontWeight="600"
                color={iss.severity === "blocker" ? "error.700" : "warning.700"}
              >
                {iss.detail}
              </Text>
              {iss.fix_instruction && (
                <Text fontSize="11px" color="gray.600" mt={0.5}>
                  修补指令：{iss.fix_instruction}
                </Text>
              )}
            </Box>
          ))}
        </Stack>
      )}

      {/* 跨章口径承诺 */}
      {claims.length > 0 && (
        <Stack spacing={0.5}>
          {claims.map((cl, idx) => (
            <Flex key={idx} align="center" gap={1.5}>
              <Badge
                bg="success.50"
                color="success.700"
                borderRadius="sm"
                px={1.5}
                fontSize="10px"
                textTransform="none"
                flexShrink={0}
              >
                {CLAIM_CATEGORY_LABELS[cl.category || "other"] || "承诺"}
              </Badge>
              <Text color="gray.700" noOfLines={1}>
                {cl.statement}
              </Text>
            </Flex>
          ))}
        </Stack>
      )}

      {extraInstruction && (
        <Text color="primary.700">补充指令：{extraInstruction}</Text>
      )}
    </Stack>
  );
}

export default function AgentTracePanel({
  traces,
  generating,
  projectStatus,
  lastError,
  completedChapterCount = 0,
  totalChapterCount = 0,
  onResumeFromBreakpoint,
  expanded,
  onToggleExpand,
  activeOutlineId,
  onJumpChapter,
}: Props) {
  const [collapsedChapters, setCollapsedChapters] = useState<Set<number>>(
    new Set(),
  );

  // 按章节聚合轨迹（保持执行时间先后顺序）
  const chapterGroups = useMemo(() => {
    const groups: Array<{
      outlineId: number;
      chapterTitle: string;
      steps: AgentTraceItem[];
      hasRunning: boolean;
      hasError: boolean;
      materialCount: number;
    }> = [];
    const byId = new Map<number, (typeof groups)[number]>();

    for (const item of traces) {
      const oid = Number(item.outlineId || 0);
      let grp = byId.get(oid);
      if (!grp) {
        grp = {
          outlineId: oid,
          chapterTitle: item.chapterTitle || `章节 #${oid}`,
          steps: [],
          hasRunning: false,
          hasError: false,
          materialCount: 0,
        };
        byId.set(oid, grp);
        groups.push(grp);
      }
      if (item.chapterTitle && grp.chapterTitle.startsWith("章节 #")) {
        grp.chapterTitle = item.chapterTitle;
      }
      grp.steps.push(item);
      const effStatus = effectiveStepStatus(item.status, generating);
      if (effStatus === "running") grp.hasRunning = true;
      if (effStatus === "error" || effStatus === "interrupted") {
        grp.hasError = true;
      }
      if (
        item.node === "evidence_hunter" &&
        item.stepKey.endsWith(":summary") &&
        Array.isArray(item.detail?.materials)
      ) {
        grp.materialCount = item.detail.materials.length;
      }
    }
    return groups;
  }, [traces, generating]);

  const latestStep = traces.length > 0 ? traces[traces.length - 1] : null;
  // 严格以真实任务运行态为准：非生成态绝不因历史残留 running 轨迹而伪造加载动画
  const anyRunning = generating;
  const hasErrorTrace =
    !generating &&
    (projectStatus === "failed" ||
      traces.some((t) => {
        const eff = effectiveStepStatus(t.status, false);
        return eff === "error" || eff === "interrupted";
      }));
  const hasCancelledTrace =
    !generating &&
    !hasErrorTrace &&
    traces.some((t) => t.status === "cancelled");

  const totalUniqueMaterials = useMemo(() => {
    const ids = new Set<number>();
    for (const t of traces) {
      if (Array.isArray(t.detail?.materials)) {
        for (const m of t.detail.materials) {
          if (m?.material_id) ids.add(Number(m.material_id));
        }
      }
    }
    return ids.size;
  }, [traces]);

  const remainingChapterCount = Math.max(
    0,
    totalChapterCount - completedChapterCount,
  );
  const canResumeFromBreakpoint =
    !generating &&
    hasErrorTrace &&
    remainingChapterCount > 0 &&
    Boolean(onResumeFromBreakpoint);

  if (!generating && traces.length === 0 && projectStatus !== "failed") {
    return null;
  }

  const toggleChapter = (oid: number) => {
    setCollapsedChapters((prev) => {
      const next = new Set(prev);
      if (next.has(oid)) next.delete(oid);
      else next.add(oid);
      return next;
    });
  };

  return (
    <Box
      flexShrink={0}
      mx={4}
      mt={3}
      mb={1.5}
      borderRadius="2xl"
      border="1px solid"
      borderColor={
        anyRunning
          ? "primary.200"
          : hasErrorTrace
            ? "error.200"
            : "workbench.line"
      }
      bg="workbench.canvas"
      boxShadow={
        expanded ? "0 8px 24px rgba(30,58,95,0.08)" : "0 2px 8px rgba(15,23,42,0.04)"
      }
      overflow="hidden"
    >
      {/* 默认折叠的单行摘要条（点击整行展开/收起） */}
      <Flex
        role="button"
        tabIndex={0}
        aria-expanded={expanded}
        align="center"
        justify="space-between"
        gap={3}
        px={3.5}
        py={2}
        cursor="pointer"
        bg={expanded ? "white" : "workbench.canvas"}
        borderBottom={expanded ? "1px solid" : undefined}
        borderColor="gray.100"
        transition="background-color 0.15s ease"
        _hover={{ bg: "white" }}
        _focusVisible={{
          boxShadow: "inset 0 0 0 2px var(--chakra-colors-primary-400)",
          outline: "none",
        }}
        onClick={onToggleExpand}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onToggleExpand();
          }
        }}
      >
        <HStack spacing={2.5} minW={0} flex={1}>
          {anyRunning ? (
            <Spinner size="xs" color="primary.600" flexShrink={0} />
          ) : hasErrorTrace ? (
            <Icon
              as={FiAlertTriangle}
              boxSize={4}
              color="error.500"
              flexShrink={0}
            />
          ) : hasCancelledTrace ? (
            <Icon
              as={FiAlertTriangle}
              boxSize={4}
              color="neutral.500"
              flexShrink={0}
            />
          ) : (
            <Icon
              as={FiCheckCircle}
              boxSize={4}
              color="success.600"
              flexShrink={0}
            />
          )}
          <Text
            fontSize="xs"
            fontWeight="700"
            color={hasErrorTrace ? "error.700" : "primary.800"}
            flexShrink={0}
          >
            AI 写作思考与取证过程
          </Text>
          {hasErrorTrace && (
            <Badge
              bg="error.50"
              color="error.700"
              border="1px solid"
              borderColor="error.200"
              borderRadius="full"
              px={2}
              py={0.5}
              fontSize="10px"
              fontWeight="700"
              flexShrink={0}
              textTransform="none"
            >
              上次写作失败
            </Badge>
          )}
          {canResumeFromBreakpoint && (
            <Tooltip
              label={
                completedChapterCount > 0
                  ? `跳过已完成的 ${completedChapterCount} 章并延续前序口径，直接续写剩余 ${remainingChapterCount} 章`
                  : `重新开始生成全部 ${remainingChapterCount} 章`
              }
              hasArrow
            >
              <Button
                size="xs"
                h="22px"
                px={2.5}
                borderRadius="full"
                bg="workbench.control"
                color="workbench.paper"
                fontWeight="600"
                fontSize="11px"
                flexShrink={0}
                leftIcon={<FiRotateCw size={11} />}
                _hover={{ bg: "workbench.controlRaised" }}
                _focusVisible={{
                  boxShadow: "0 0 0 2px var(--chakra-colors-gold-400)",
                  outline: "none",
                }}
                onClick={(e) => {
                  e.stopPropagation();
                  onResumeFromBreakpoint?.();
                }}
              >
                {completedChapterCount > 0
                  ? `断点重试（剩余 ${remainingChapterCount} 章）`
                  : "重新生成"}
              </Button>
            </Tooltip>
          )}
          {hasCancelledTrace && (
            <Badge
              bg="neutral.100"
              color="neutral.600"
              borderRadius="full"
              px={2}
              py={0.5}
              fontSize="10px"
              fontWeight="700"
              flexShrink={0}
              textTransform="none"
            >
              已停止
            </Badge>
          )}
          <Text
            fontSize="xs"
            color={hasErrorTrace ? "error.600" : "gray.600"}
            noOfLines={1}
            minW={0}
          >
            {hasErrorTrace && lastError
              ? lastError
              : latestStep
                ? `${latestStep.chapterTitle ? `${latestStep.chapterTitle} · ` : ""}${latestStep.title}`
                : "正在初始化写作任务与检索上下文…"}
          </Text>
        </HStack>

        <HStack spacing={2} flexShrink={0}>
          {totalUniqueMaterials > 0 && (
            <Badge
              bg="gold.50"
              color="primary.700"
              border="1px solid"
              borderColor="gold.200"
              borderRadius="full"
              px={2}
              py={0.5}
              fontSize="11px"
              fontWeight="600"
              textTransform="none"
            >
              引用 {totalUniqueMaterials} 份素材
            </Badge>
          )}
          <Badge
            bg={anyRunning ? "primary.50" : "neutral.100"}
            color={anyRunning ? "primary.700" : "gray.600"}
            borderRadius="full"
            px={2}
            py={0.5}
            fontSize="11px"
            fontWeight="600"
            textTransform="none"
          >
            {traces.length} 步
          </Badge>
          <Flex align="center" gap={1} fontSize="xs" color="primary.600" fontWeight="600">
            <Text>{expanded ? "收起" : "展开"}</Text>
            <Icon as={expanded ? FiChevronDown : FiChevronRight} boxSize={3.5} />
          </Flex>
        </HStack>
      </Flex>

      {/* 展开后的分章推理与工具调用时间线 */}
      <Collapse in={expanded} animateOpacity>
        <Box
          px={3.5}
          py={3}
          maxH="40vh"
          overflowY="auto"
          bg="white"
        >
          {chapterGroups.length === 0 ? (
            <Flex align="center" gap={2} py={2} color="gray.500" fontSize="xs">
              <Spinner size="xs" color="primary.500" />
              <Text>正在连接写标 Agent 并加载项目招标背景与素材索引…</Text>
            </Flex>
          ) : (
            <Stack spacing={3}>
              {chapterGroups.map((group, gIdx) => {
                const isLatest = gIdx === chapterGroups.length - 1;
                const isActive =
                  activeOutlineId && group.outlineId === activeOutlineId;
                const isCollapsed =
                  !isLatest && collapsedChapters.has(group.outlineId);
                return (
                  <Box
                    key={group.outlineId}
                    borderRadius="12px"
                    border="1px solid"
                    borderColor={
                      group.hasRunning || isActive
                        ? "primary.200"
                        : "gray.100"
                    }
                    bg="workbench.canvas"
                    overflow="hidden"
                  >
                    <Flex
                      align="center"
                      justify="space-between"
                      gap={2}
                      px={3}
                      py={2}
                      bg={group.hasRunning ? "primary.50" : "neutral.50"}
                      borderBottom={isCollapsed ? undefined : "1px solid"}
                      borderColor="gray.100"
                      cursor="pointer"
                      onClick={() => toggleChapter(group.outlineId)}
                    >
                      <HStack spacing={2} minW={0}>
                        <Icon
                          as={isCollapsed ? FiChevronRight : FiChevronDown}
                          boxSize={3.5}
                          color="gray.500"
                        />
                        <Text
                          fontSize="xs"
                          fontWeight="700"
                          color="gray.800"
                          noOfLines={1}
                        >
                          {group.chapterTitle}
                        </Text>
                        <Badge
                          bg="white"
                          color="gray.600"
                          border="1px solid"
                          borderColor="gray.200"
                          borderRadius="full"
                          px={1.5}
                          fontSize="10px"
                          textTransform="none"
                        >
                          {group.steps.length} 步
                        </Badge>
                      </HStack>

                      {onJumpChapter && group.outlineId > 0 && (
                        <Button
                          size="xs"
                          variant="ghost"
                          color="primary.600"
                          h="22px"
                          px={2}
                          fontSize="11px"
                          onClick={(e) => {
                            e.stopPropagation();
                            onJumpChapter(group.outlineId);
                          }}
                        >
                          定位章节
                        </Button>
                      )}
                    </Flex>

                    <Collapse in={!isCollapsed} animateOpacity>
                      <Stack spacing={2.5} px={3} py={2.5}>
                        {group.steps.map((step) => {
                          const effStatus = effectiveStepStatus(
                            step.status,
                            generating,
                          );
                          const st = statusStyle(effStatus);
                          const meta = NODE_META[step.node] || {
                            label: step.node || "步骤",
                            icon: FiCpu,
                            color: "primary.600",
                          };
                          return (
                            <Box key={step.stepKey || `${step.node}-${step.title}`}>
                              <Flex
                                align="center"
                                justify="space-between"
                                gap={3}
                              >
                                <HStack spacing={2} minW={0} flex={1}>
                                  {effStatus === "running" ? (
                                    <Spinner
                                      size="xs"
                                      color="primary.600"
                                      flexShrink={0}
                                    />
                                  ) : effStatus === "error" ||
                                    effStatus === "interrupted" ? (
                                    <Icon
                                      as={FiAlertTriangle}
                                      boxSize={4}
                                      color="error.500"
                                      flexShrink={0}
                                    />
                                  ) : effStatus === "cancelled" ? (
                                    <Icon
                                      as={FiAlertTriangle}
                                      boxSize={4}
                                      color="neutral.500"
                                      flexShrink={0}
                                    />
                                  ) : effStatus === "warning" ? (
                                    <Icon
                                      as={FiAlertTriangle}
                                      boxSize={4}
                                      color="warning.600"
                                      flexShrink={0}
                                    />
                                  ) : (
                                    <Icon
                                      as={FiCheckCircle}
                                      boxSize={4}
                                      color="success.600"
                                      flexShrink={0}
                                    />
                                  )}
                                  <Badge
                                    bg="white"
                                    color={meta.color}
                                    border="1px solid"
                                    borderColor="gray.200"
                                    borderRadius="md"
                                    px={1.5}
                                    fontSize="10px"
                                    fontWeight="600"
                                    flexShrink={0}
                                    textTransform="none"
                                  >
                                    {meta.label}
                                  </Badge>
                                  <Text
                                    fontSize="xs"
                                    fontWeight={
                                      effStatus === "running" ? "700" : "600"
                                    }
                                    color={
                                      effStatus === "running"
                                        ? "workbench.text"
                                        : effStatus === "error" ||
                                            effStatus === "interrupted"
                                          ? "error.700"
                                          : "gray.700"
                                    }
                                    overflowWrap="anywhere"
                                  >
                                    {step.title}
                                  </Text>
                                </HStack>
                                <Badge
                                  flexShrink={0}
                                  px={2}
                                  py={0.5}
                                  borderRadius="full"
                                  fontSize="10px"
                                  fontWeight="700"
                                  textTransform="none"
                                  bg={st.bg}
                                  color={st.color}
                                  border="1px solid"
                                  borderColor={st.border}
                                >
                                  {st.label}
                                </Badge>
                              </Flex>
                              <StepDetailBlock item={step} />
                            </Box>
                          );
                        })}
                      </Stack>
                    </Collapse>
                  </Box>
                );
              })}
            </Stack>
          )}
        </Box>
      </Collapse>
    </Box>
  );
}
