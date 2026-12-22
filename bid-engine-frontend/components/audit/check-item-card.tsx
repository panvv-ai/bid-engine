"use client";

/* Hallmark · component: check-item-card (bid-audit V2) · genre: modern-minimal · theme: BidEngine deep-sea/gold
 * states: default · hover · focus-visible · active · disabled · loading · error · success · empty-evidence
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V5
 */

/* eslint-disable no-nested-ternary */

import React, { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Collapse,
  Flex,
  IconButton,
  SimpleGrid,
  Text,
  Textarea,
  Tooltip,
  useToast,
} from "@chakra-ui/react";
import {
  FiAlertCircle,
  FiArrowUpRight,
  FiCheck,
  FiChevronDown,
  FiChevronRight,
  FiChevronUp,
  FiClock,
  FiEdit3,
  FiFilePlus,
  FiPlus,
  FiRefreshCw,
  FiSearch,
  FiTrash2,
  FiX,
} from "react-icons/fi";
import {
  ChecklistItem,
  DIMENSION_META,
  RISK_TIER_META,
  ReviewAgentTraceItem,
  SOURCE_LABELS,
  REVIEW_STATUS_META,
  SEVERITY_META,
  findingMeta,
  toTraceRefs,
  TraceRef,
} from "./types";
import { ReviewTraceTimeline } from "./review-agent-trace-panel";

interface Props {
  item: ChecklistItem;
  traces?: ReviewAgentTraceItem[];
  highlighted?: boolean;
  onTrace: (refs: TraceRef[], side: "tender" | "bid") => void;
  onUpdate: (
    itemId: number,
    reviewStatus: string,
    note: string,
  ) => Promise<void>;
  onOpenRecheck: (item: ChecklistItem) => void;
  onOpenResume: (item: ChecklistItem) => void;
  onDelete: (itemId: number) => void;
  onSaveRule: (itemId: number) => Promise<void>;
}

const MAX_COLLAPSED_EVIDENCES = 3;

const CONFIDENCE_LABELS: Record<string, string> = {
  high: "高置信度",
  medium: "中置信度",
  low: "低置信度",
};

function formatConfidence(raw?: string): string {
  if (!raw) return "";
  return CONFIDENCE_LABELS[raw.toLowerCase()] || `置信度 ${raw}`;
}

function formatHitlReason(raw?: string): string {
  if (!raw || !raw.trim()) {
    return "当前判定存在高风险存疑，可补充投标页码或线索重新取证，或直接确认结论。";
  }
  return raw
    .replace(/“error”|"error"/gi, "“高风险”")
    .replace(/“warning”|"warning"/gi, "“需整改”")
    .replace(/“not_found”|"not_found"/gi, "“未找到依据”")
    .replace(/[（(]\s*置信度\s*[:：]\s*high\s*[）)]/gi, "（高置信度）")
    .replace(/[（(]\s*置信度\s*[:：]\s*medium\s*[）)]/gi, "（中置信度）")
    .replace(/[（(]\s*置信度\s*[:：]\s*low\s*[）)]/gi, "（低置信度）");
}

function findingDotColor(status?: string): string {
  if (status === "error" || status === "not_found") return "error.500";
  if (status === "warning") return "warning.500";
  if (status === "pass") return "success.500";
  return "neutral.400";
}

// 人工复核决策项配置（待裁决态只展示 通过/驳回；已裁决态收拢为唯一实心结论 + 修改入口）
const DECISION_OPTIONS = [
  {
    key: "confirmed",
    actionLabel: "通过",
    decidedLabel: "已人工通过",
    hint: "人工核验通过，并同步关闭对应整改项",
    icon: FiCheck,
    idleBorder: "success.300",
    idleColor: "success.700",
    hoverBg: "success.50",
    activeBg: "success.600",
    activeBorder: "success.600",
    activeShadow: "0 1px 4px rgba(5, 150, 105, 0.26)",
  },
  {
    key: "rejected",
    actionLabel: "驳回",
    decidedLabel: "已人工驳回",
    hint: "人工判定存在问题，需整改处理",
    icon: FiX,
    idleBorder: "error.300",
    idleColor: "error.700",
    hoverBg: "error.50",
    activeBg: "error.600",
    activeBorder: "error.600",
    activeShadow: "0 1px 4px rgba(220, 38, 38, 0.26)",
  },
] as const;

/** 人工复核两态控件：待裁决展示主操作，已裁决收拢为唯一结论徽章 + 轻量“修改”入口 */
function ReviewStatusButtons({
  value,
  disabled,
  onChange,
}: {
  value: string;
  disabled?: boolean;
  // eslint-disable-next-line no-unused-vars
  onChange: (status: string) => void;
}) {
  const [editing, setEditing] = useState(false);

  useEffect(() => {
    setEditing(false);
  }, [value]);

  const decidedOption = DECISION_OPTIONS.find((opt) => opt.key === value);

  // 已裁决态（confirmed / rejected）且未处于修改中：只渲染唯一选中结论 + 轻量修改按钮
  if (decidedOption && !editing) {
    const DecidedIcon = decidedOption.icon;
    return (
      <Flex
        align="center"
        gap={2}
        flexWrap="wrap"
        opacity={disabled ? 0.7 : 1}
        pointerEvents={disabled ? "none" : undefined}
      >
        <Flex
          align="center"
          gap={1.5}
          px={3}
          py="5px"
          borderRadius="full"
          bg={decidedOption.activeBg}
          color="white"
          boxShadow={decidedOption.activeShadow}
          fontSize="11px"
          fontWeight={700}
          lineHeight={1.2}
          whiteSpace="nowrap"
        >
          <Box as={DecidedIcon} boxSize={3} flexShrink={0} />
          {decidedOption.decidedLabel}
        </Flex>
        <Button
          size="xs"
          variant="ghost"
          h="24px"
          px={2}
          fontSize="11px"
          fontWeight={500}
          color="neutral.500"
          borderRadius="full"
          _hover={{ bg: "whiteAlpha.900", color: "workbench.text" }}
          _active={{ bg: "white" }}
          _focusVisible={{
            outline: "2px solid",
            outlineColor: "gold.400",
            outlineOffset: "2px",
          }}
          isDisabled={disabled}
          onClick={() => setEditing(true)}
        >
          修改
        </Button>
      </Flex>
    );
  }

  // 待裁决态（pending）或修改结论态（editing）：展示清晰决策按钮
  return (
    <Flex
      role="radiogroup"
      aria-label="人工复核操作"
      align="center"
      gap={1.5}
      flexWrap="wrap"
      opacity={disabled ? 0.7 : 1}
      pointerEvents={disabled ? "none" : undefined}
    >
      {DECISION_OPTIONS.map((option) => {
        const isCurrent = option.key === value;
        const OptionIcon = option.icon;
        return (
          <Tooltip
            key={option.key}
            label={option.hint}
            hasArrow
            openDelay={200}
          >
            <Flex
              as="button"
              type="button"
              role="radio"
              aria-checked={isCurrent}
              aria-disabled={disabled}
              onClick={() => {
                if (disabled) return;
                setEditing(false);
                onChange(option.key);
              }}
              align="center"
              gap={1}
              px={2.5}
              py="4px"
              borderRadius="full"
              border="1px solid"
              borderColor={isCurrent ? option.activeBorder : option.idleBorder}
              bg={isCurrent ? option.activeBg : "white"}
              color={isCurrent ? "white" : option.idleColor}
              boxShadow={isCurrent ? option.activeShadow : undefined}
              fontSize="11px"
              fontWeight={isCurrent ? 700 : 600}
              lineHeight={1.2}
              whiteSpace="nowrap"
              cursor="pointer"
              transition="background-color 0.16s ease, border-color 0.16s ease, color 0.16s ease, box-shadow 0.16s ease, transform 0.12s ease"
              _hover={isCurrent ? { opacity: 0.94 } : { bg: option.hoverBg }}
              _active={{ transform: "translateY(0.5px)" }}
              _focusVisible={{
                outline: "2px solid",
                outlineColor: "gold.400",
                outlineOffset: "2px",
              }}
            >
              <Box as={OptionIcon} boxSize={3} flexShrink={0} />
              {option.actionLabel}
            </Flex>
          </Tooltip>
        );
      })}
      {editing && (
        <>
          <Tooltip label="撤回当前复核结论，恢复为待处理" hasArrow openDelay={200}>
            <Flex
              as="button"
              type="button"
              onClick={() => {
                if (disabled) return;
                setEditing(false);
                onChange("pending");
              }}
              align="center"
              gap={1}
              px={2.5}
              py="4px"
              borderRadius="full"
              border="1px solid"
              borderColor="warning.300"
              bg="white"
              color="warning.700"
              fontSize="11px"
              fontWeight={600}
              lineHeight={1.2}
              whiteSpace="nowrap"
              cursor="pointer"
              transition="background-color 0.16s ease"
              _hover={{ bg: "warning.50" }}
              _focusVisible={{
                outline: "2px solid",
                outlineColor: "gold.400",
                outlineOffset: "2px",
              }}
            >
              <Box as={FiClock} boxSize={3} flexShrink={0} />
              撤回待处理
            </Flex>
          </Tooltip>
          <Button
            size="xs"
            variant="ghost"
            h="24px"
            px={2}
            fontSize="11px"
            fontWeight={500}
            color="neutral.500"
            borderRadius="full"
            _hover={{ bg: "whiteAlpha.900", color: "workbench.text" }}
            onClick={() => setEditing(false)}
          >
            取消
          </Button>
        </>
      )}
    </Flex>
  );
}

const CheckItemCard = React.memo(function CheckItemCard({
  item,
  traces,
  highlighted,
  onTrace,
  onUpdate,
  onOpenRecheck,
  onOpenResume,
  onDelete,
  onSaveRule,
}: Props) {
  const [expanded, setExpanded] = useState(false);
  const [showAllEvidence, setShowAllEvidence] = useState(false);
  const [traceOpen, setTraceOpen] = useState(false);
  // 若该项暂无自动判定且无证据（如人工自建项），默认展开判定标准，避免卡片过空
  const [criteriaOpen, setCriteriaOpen] = useState(
    () => !item.finding && (!item.evidences || item.evidences.length === 0),
  );
  const [noteOpen, setNoteOpen] = useState(() =>
    Boolean((item.review_note || "").trim()),
  );
  const [note, setNote] = useState(item.review_note || "");
  const [updating, setUpdating] = useState(false);
  const [savingRule, setSavingRule] = useState(false);
  const toast = useToast();

  useEffect(() => {
    setNote(item.review_note || "");
  }, [item.review_note]);

  useEffect(() => {
    if (highlighted) setExpanded(true);
  }, [highlighted]);

  const dim = DIMENSION_META[item.dimension] || {
    label: item.dimension,
    color: "neutral.600",
    bg: "neutral.50",
  };
  const finding = findingMeta(item.finding?.status);
  const review =
    REVIEW_STATUS_META[item.review_status] || REVIEW_STATUS_META.pending;
  const sev = SEVERITY_META[item.finding?.severity || item.severity];
  // 人工自建项不参与 AI 判定，不渲染“AI · 待判定”，避免语义误导
  const hasAiVerdict = Boolean(item.finding) || item.source !== "user";
  // 头部风险标签去重：若右侧已显示相同文案（如“AI · 高风险”），左侧不重复贴“高风险”
  const showSeverityInHeader = Boolean(
    sev?.label && (!hasAiVerdict || finding.label !== sev.label),
  );

  const evidences = item.evidences || [];
  const tenderEvidences = evidences.filter((e) => e.side === "tender");
  const bidEvidences = evidences.filter((e) => e.side === "bid");
  const materialEvidences = evidences.filter((e) => e.side === "material");
  const tenderTrace = toTraceRefs(tenderEvidences);
  const bidTrace = toTraceRefs(bidEvidences);
  const distinctBidTraces = bidTrace.filter(
    (ref, index, arr) =>
      arr.findIndex((r) => r.fileId === ref.fileId && r.page === ref.page) ===
      index,
  );
  const riskTierMeta = item.risk_tier ? RISK_TIER_META[item.risk_tier] : null;
  const visibleEvidences = showAllEvidence
    ? evidences
    : evidences.slice(0, MAX_COLLAPSED_EVIDENCES);
  const hiddenEvidenceCount = Math.max(
    evidences.length - MAX_COLLAPSED_EVIDENCES,
    0,
  );

  const hasCriteriaSection = Boolean(
    item.requirement ||
      item.expected_evidence ||
      item.tender_quote ||
      tenderTrace.length > 0,
  );

  const savedNote = item.review_note || "";
  const hasNote = Boolean(note.trim());
  const isNoteDirty = note !== savedNote;
  const showNoteEditor = noteOpen;

  const doUpdate = useCallback(
    async (status: string) => {
      setUpdating(true);
      try {
        await onUpdate(item.id, status, note);
        toast({ title: "已保存复核状态", status: "success", duration: 1500 });
      } catch (e: any) {
        toast({ title: e?.message || "更新失败", status: "error" });
      } finally {
        setUpdating(false);
      }
    },
    [item.id, note, onUpdate, toast],
  );

  const isWaitingHITL = item.hitl_status === "waiting_input";
  const checkedPages = item.hitl?.checked_pages || [];

  const doSaveRule = useCallback(async () => {
    setSavingRule(true);
    try {
      await onSaveRule(item.id);
      toast({ title: "已沉淀为企业规则", status: "success" });
    } catch (e: any) {
      toast({ title: e?.message || "沉淀失败", status: "error" });
    } finally {
      setSavingRule(false);
    }
  }, [item.id, onSaveRule, toast]);

  const isAlert =
    item.finding?.status === "error" ||
    item.finding?.status === "warning" ||
    item.finding?.status === "not_found";
  const isHumanConfirmed = item.review_status === "confirmed";
  const isHumanRejected = item.review_status === "rejected";

  const dockTheme = isHumanConfirmed
    ? {
        bg: "success.50",
        border: "success.200",
        labelColor: "success.700",
        divider: "success.200",
      }
    : isHumanRejected
      ? {
          bg: "error.50",
          border: "error.200",
          labelColor: "error.700",
          divider: "error.200",
        }
      : {
          bg: "primary.50",
          border: "primary.100",
          labelColor: "primary.600",
          divider: "primary.200",
        };

  const engineLabel =
    item.finding?.engine === "rule"
      ? "规则引擎"
      : item.finding?.engine === "langgraph"
        ? "AI 智能体"
        : "AI 判定";
  const confidenceText = formatConfidence(item.finding?.confidence);

  return (
    <Box
      border="1px solid"
      borderColor={
        highlighted
          ? "gold.400"
          : isHumanConfirmed
            ? "success.200"
            : isAlert || isHumanRejected
              ? "error.200"
              : "neutral.200"
      }
      borderLeft="3px solid"
      borderLeftColor={
        isHumanConfirmed
          ? "success.500"
          : isHumanRejected ||
              item.finding?.status === "error" ||
              item.finding?.status === "not_found"
            ? "error.500"
            : item.finding?.status === "warning"
              ? "warning.500"
              : item.finding?.status === "pass"
                ? "success.500"
                : "neutral.300"
      }
      borderRadius="xl"
      bg="white"
      overflow="hidden"
      transition="border-color 0.2s ease, box-shadow 0.2s ease"
      boxShadow={
        highlighted
          ? "0 0 0 3px rgba(212,168,83,0.18)"
          : "0 1px 2px rgba(15, 23, 42, 0.04)"
      }
    >
      {/* 1. 头部：精简去重，突出检查项标题与双状态徽章 */}
      <Flex
        align="center"
        gap={2}
        px={3.5}
        py={3}
        cursor="pointer"
        borderBottom={expanded ? "1px solid" : undefined}
        borderBottomColor="neutral.100"
        onClick={() => setExpanded((v) => !v)}
        _hover={{ bg: "neutral.50" }}
      >
        <Box flex={1} minW={0}>
          <Flex align="center" gap={1.5} flexWrap="wrap" mb={1}>
            <Badge
              variant="subtle"
              bg={dim.bg}
              color={dim.color}
              fontSize="10px"
              fontWeight="600"
              borderRadius="full"
              px={2}
            >
              {dim.label}
            </Badge>
            {riskTierMeta && (
              <Badge
                variant="subtle"
                bg={riskTierMeta.bg}
                color={riskTierMeta.color}
                border="1px solid"
                borderColor={riskTierMeta.border}
                fontSize="10px"
                fontWeight="700"
                borderRadius="full"
                px={2}
              >
                {riskTierMeta.label}
              </Badge>
            )}
            {item.full_score > 0 && (
              <Badge
                variant="subtle"
                bg="gold.50"
                color="gold.700"
                fontSize="10px"
                fontWeight="600"
                borderRadius="full"
                px={2}
              >
                满分 {item.full_score}
              </Badge>
            )}
            {showSeverityInHeader && (
              <Text fontSize="10px" fontWeight="700" color={sev.color}>
                {sev.label}
              </Text>
            )}
            {isWaitingHITL && (
              <Badge
                variant="solid"
                bg="gold.500"
                color="workbench.control"
                fontSize="10px"
                fontWeight="700"
                borderRadius="full"
                px={2}
              >
                待补充线索
              </Badge>
            )}
          </Flex>
          <Text
            fontSize="14px"
            fontWeight="600"
            color="workbench.text"
            lineHeight="1.35"
            noOfLines={expanded ? undefined : 1}
          >
            {item.title}
          </Text>
        </Box>

        <Flex align="center" gap={1.5} flexShrink={0}>
          {hasAiVerdict && (
            <Tooltip
              label="AI 或规则判定结论（自动生成，与人工复核相互独立）"
              hasArrow
              openDelay={200}
            >
              <Badge
                variant="subtle"
                bg={finding.bg}
                color={finding.color}
                fontSize="11px"
                fontWeight="600"
                borderRadius="full"
                px={2.5}
                py={0.5}
              >
                AI · {finding.label}
              </Badge>
            </Tooltip>
          )}
          <Tooltip
            label="人工复核状态（复核结论，不改变 AI 判定）"
            hasArrow
            openDelay={200}
          >
            <Badge
              variant="subtle"
              bg={review.bg}
              color={review.color}
              fontSize="10px"
              fontWeight="600"
              borderRadius="full"
              px={2}
              py={0.5}
            >
              人工 · {review.label}
            </Badge>
          </Tooltip>
          <IconButton
            aria-label={expanded ? "收起" : "展开"}
            icon={expanded ? <FiChevronUp /> : <FiChevronDown />}
            size="xs"
            variant="ghost"
            color="neutral.400"
          />
        </Flex>
      </Flex>

      <Collapse in={expanded} animateOpacity>
        <Box>
          {/* 2. 顶部待协同条（仅高风险 HITL 挂起项展示，业务化精简文案） */}
          {isWaitingHITL && (
            <Flex
              mx={3.5}
              mt={3}
              px={3}
              py={2}
              borderRadius="lg"
              bg="gold.50"
              border="1px solid"
              borderColor="gold.200"
              align={{ base: "flex-start", sm: "center" }}
              direction={{ base: "column", sm: "row" }}
              justify="space-between"
              gap={2}
            >
              <Flex align="flex-start" gap={2} minW={0} flex={1}>
                <Box color="gold.700" mt="2px" flexShrink={0}>
                  <FiAlertCircle size={14} />
                </Box>
                <Box minW={0}>
                  <Flex align="center" gap={2} flexWrap="wrap">
                    <Text
                      fontSize="12px"
                      fontWeight="600"
                      color="workbench.text"
                    >
                      高风险项待人工协同
                    </Text>
                    {checkedPages.length > 0 && (
                      <Tooltip
                        label={`已核查页码：${checkedPages.map((p) => `P${p}`).join("、")}`}
                        hasArrow
                        openDelay={150}
                      >
                        <Box
                          as="span"
                          fontSize="10px"
                          fontWeight="600"
                          px={1.5}
                          py="1px"
                          borderRadius="md"
                          bg="gold.100"
                          color="gold.800"
                          cursor="default"
                        >
                          已核查 {checkedPages.length} 页
                        </Box>
                      </Tooltip>
                    )}
                  </Flex>
                  <Text
                    fontSize="11px"
                    color="neutral.600"
                    mt={0.5}
                    lineHeight="1.45"
                  >
                    {formatHitlReason(item.hitl?.reason)}
                  </Text>
                </Box>
              </Flex>
              <Button
                size="xs"
                bg="workbench.control"
                color="workbench.paper"
                borderRadius="lg"
                px={3}
                minH="28px"
                fontWeight="600"
                flexShrink={0}
                _hover={{ bg: "workbench.controlRaised" }}
                _focusVisible={{
                  outline: "2px solid",
                  outlineColor: "gold.400",
                  outlineOffset: "2px",
                }}
                onClick={() => onOpenResume(item)}
              >
                补充线索 / 确认
              </Button>
            </Flex>
          )}

          {/* 3. 核心区：判定结论与整改建议（置顶、白底直出、去盒化） */}
          {item.finding && (
            <Box px={3.5} pt={3.5} pb={3}>
              <Flex
                align="center"
                justify="space-between"
                gap={2}
                mb={1.5}
                flexWrap="wrap"
              >
                <Flex align="center" gap={1.5}>
                  <Box
                    boxSize="6px"
                    borderRadius="full"
                    bg={findingDotColor(item.finding.status)}
                    flexShrink={0}
                  />
                  <Text fontSize="11px" fontWeight="600" color="neutral.600">
                    判定结论
                  </Text>
                </Flex>
                <Text fontSize="11px" color="neutral.400">
                  {engineLabel}
                  {item.finding.model ? ` · ${item.finding.model}` : ""}
                  {confidenceText ? ` · ${confidenceText}` : ""}
                </Text>
              </Flex>

              <Text
                fontSize="13px"
                color="neutral.800"
                lineHeight="1.68"
                whiteSpace="pre-wrap"
              >
                {item.finding.reason || "—"}
              </Text>

              {item.finding.suggestion && (
                <Box
                  mt={2.5}
                  pl={3}
                  pr={2.5}
                  py={2}
                  borderRightRadius="md"
                  bg="warning.50"
                  borderLeft="3px solid"
                  borderLeftColor="warning.500"
                >
                  <Text
                    fontSize="11px"
                    fontWeight="600"
                    color="warning.700"
                    mb={0.5}
                  >
                    整改建议
                  </Text>
                  <Text
                    fontSize="12px"
                    color="neutral.700"
                    lineHeight="1.6"
                    whiteSpace="pre-wrap"
                  >
                    {item.finding.suggestion}
                  </Text>
                </Box>
              )}
            </Box>
          )}

          {item.finding && (
            <Box mx={3.5} borderTop="1px solid" borderColor="neutral.100" />
          )}

          {/* 4. 核验区：定位证据（按招标基准 / 投标多页定位 / 企业素材支持一键多页跳转） */}
          <Box px={3.5} py={3}>
            <Flex
              align="center"
              justify="space-between"
              gap={2}
              mb={1.5}
              flexWrap="wrap"
            >
              <Flex align="center" gap={2} flexWrap="wrap">
                <Text fontSize="11px" fontWeight="600" color="neutral.600">
                  定位证据（{evidences.length}）
                </Text>
                {(tenderEvidences.length > 0 ||
                  bidEvidences.length > 0 ||
                  materialEvidences.length > 0) && (
                  <Text
                    fontSize="10px"
                    color="neutral.400"
                    style={{ fontVariantNumeric: "tabular-nums" }}
                  >
                    {[
                      tenderEvidences.length > 0
                        ? `招标基准 ${tenderEvidences.length}`
                        : "",
                      bidEvidences.length > 0
                        ? `投标定位 ${bidEvidences.length}`
                        : "",
                      materialEvidences.length > 0
                        ? `企业素材 ${materialEvidences.length}`
                        : "",
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </Text>
                )}
              </Flex>
              <Flex align="center" gap={1.5} flexWrap="wrap">
                {tenderTrace.length > 0 && (
                  <Button
                    size="xs"
                    variant="outline"
                    color="primary.600"
                    borderColor="primary.100"
                    bg="white"
                    h="22px"
                    px={2.5}
                    fontSize="11px"
                    fontWeight="500"
                    borderRadius="full"
                    leftIcon={<FiSearch size={11} />}
                    _hover={{ bg: "primary.50", borderColor: "primary.200" }}
                    onClick={() => onTrace(tenderTrace, "tender")}
                  >
                    招标基准 P{tenderTrace[0].page}
                  </Button>
                )}
                {distinctBidTraces.slice(0, 4).map((ref, idx) => (
                  <Button
                    key={`${ref.fileId}-${ref.page}-${idx}`}
                    size="xs"
                    variant="outline"
                    color="info.600"
                    borderColor="info.200"
                    bg="white"
                    h="22px"
                    px={2.5}
                    fontSize="11px"
                    fontWeight="500"
                    borderRadius="full"
                    leftIcon={<FiSearch size={11} />}
                    _hover={{ bg: "info.50", borderColor: "info.300" }}
                    style={{ fontVariantNumeric: "tabular-nums" }}
                    onClick={() => onTrace([ref], "bid")}
                  >
                    投标 P{ref.page}
                  </Button>
                ))}
                {distinctBidTraces.length > 4 && (
                  <Text fontSize="10px" color="neutral.400">
                    +{distinctBidTraces.length - 4} 页
                  </Text>
                )}
              </Flex>
            </Flex>

            {evidences.length === 0 ? (
              <Text fontSize="12px" color="warning.700" py={1}>
                未定位到原文证据，请结合右侧文档核验或补充线索复检。
              </Text>
            ) : (
              <Box>
                {visibleEvidences.map((e, idx) => {
                  const isMaterial = e.side === "material";
                  const isBid = e.side === "bid";
                  const canJump = !isMaterial && e.file_id > 0 && e.page_no > 0;
                  const sideLabel = isMaterial
                    ? "素材库"
                    : isBid
                      ? "投标"
                      : "招标";
                  const badgeBg = isMaterial
                    ? "gold.100"
                    : isBid
                      ? "info.100"
                      : "primary.50";
                  const badgeColor = isMaterial
                    ? "workbench.control"
                    : isBid
                      ? "info.700"
                      : "primary.600";

                  const handleJump = () => {
                    if (!canJump) return;
                    onTrace(
                      [
                        {
                          fileId: e.file_id,
                          fileName: e.file_name || "",
                          page: e.page_no || 1,
                          quote: e.quote || "",
                        },
                      ],
                      isBid ? "bid" : "tender",
                    );
                  };

                  const tooltipLabel = isMaterial
                    ? e.file_name
                      ? `素材库来源：${e.file_name}`
                      : undefined
                    : canJump
                      ? `点击跳转至${sideLabel}原文 P${e.page_no}${e.file_name ? `（${e.file_name}）` : ""}`
                      : e.file_name || undefined;

                  return (
                    <Tooltip
                      key={e.id}
                      label={tooltipLabel}
                      isDisabled={!tooltipLabel}
                      hasArrow
                      openDelay={250}
                      placement="top"
                    >
                      <Flex
                        gap={2.5}
                        align="flex-start"
                        py={2}
                        px={1.5}
                        mx={-1.5}
                        borderRadius="md"
                        borderBottom={
                          idx < visibleEvidences.length - 1
                            ? "1px solid"
                            : undefined
                        }
                        borderColor="neutral.100"
                        cursor={canJump ? "pointer" : "default"}
                        transition="background-color 0.15s ease"
                        role="group"
                        _hover={canJump ? { bg: "neutral.50" } : undefined}
                        onClick={canJump ? handleJump : undefined}
                      >
                        <Box
                          as="span"
                          flexShrink={0}
                          mt="2px"
                          minW="40px"
                          textAlign="center"
                          px={1.5}
                          py="1px"
                          borderRadius="4px"
                          bg={badgeBg}
                          color={badgeColor}
                          fontSize="10px"
                          fontWeight={isMaterial ? 700 : 600}
                          lineHeight="1.4"
                        >
                          {sideLabel}
                        </Box>
                        <Text
                          flex={1}
                          minW={0}
                          fontSize="12px"
                          color="neutral.700"
                          lineHeight="1.55"
                          whiteSpace="pre-wrap"
                        >
                          {isMaterial && e.file_name ? (
                            <Text
                              as="span"
                              fontWeight={600}
                              color="workbench.text"
                              mr={1}
                            >
                              {e.file_name}：
                            </Text>
                          ) : null}
                          {e.quote || "（该位置无文本引用）"}
                        </Text>
                        {!isMaterial && e.page_no > 0 && (
                          <Flex
                            as="span"
                            flexShrink={0}
                            mt="1px"
                            align="center"
                            gap={0.5}
                            px={2}
                            py="1px"
                            borderRadius="full"
                            bg="primary.50"
                            border="1px solid"
                            borderColor="primary.100"
                            color={canJump ? "primary.600" : "neutral.500"}
                            fontSize="11px"
                            fontWeight="600"
                            sx={{ fontVariantNumeric: "tabular-nums" }}
                            transition="background-color 0.15s ease, border-color 0.15s ease"
                            _groupHover={
                              canJump
                                ? {
                                    bg: "primary.100",
                                    borderColor: "primary.300",
                                    color: "primary.700",
                                  }
                                : undefined
                            }
                          >
                            P{e.page_no}
                            {canJump && <FiArrowUpRight size={10} />}
                          </Flex>
                        )}
                      </Flex>
                    </Tooltip>
                  );
                })}

                {hiddenEvidenceCount > 0 && (
                  <Button
                    mt={1}
                    size="xs"
                    variant="link"
                    color="primary.600"
                    fontSize="11px"
                    fontWeight="500"
                    rightIcon={
                      showAllEvidence ? (
                        <FiChevronUp size={13} />
                      ) : (
                        <FiChevronDown size={13} />
                      )
                    }
                    onClick={() => setShowAllEvidence((v) => !v)}
                  >
                    {showAllEvidence
                      ? "收起多余证据"
                      : `展开其余 ${hiddenEvidenceCount} 条证据`}
                  </Button>
                )}
              </Box>
            )}
          </Box>

          {/* 5. 参考区：判定标准与招标依据（默认折叠为一行） */}
          {hasCriteriaSection && (
            <>
              <Box mx={3.5} borderTop="1px solid" borderColor="neutral.100" />
              <Box px={3.5} py={2.5}>
                <Flex align="center" justify="space-between" gap={2}>
                  <Flex
                    as="button"
                    type="button"
                    align="center"
                    gap={1.5}
                    minW={0}
                    flex={1}
                    textAlign="left"
                    cursor="pointer"
                    onClick={() => setCriteriaOpen((v) => !v)}
                    _hover={{ color: "workbench.text" }}
                    _focusVisible={{
                      outline: "2px solid",
                      outlineColor: "gold.400",
                      outlineOffset: "2px",
                      borderRadius: "sm",
                    }}
                  >
                    <Box
                      color="neutral.500"
                      flexShrink={0}
                      transform={criteriaOpen ? "rotate(90deg)" : undefined}
                      transition="transform 0.18s ease"
                    >
                      <FiChevronRight size={13} />
                    </Box>
                    <Text
                      fontSize="11px"
                      fontWeight="600"
                      color="neutral.600"
                      flexShrink={0}
                    >
                      判定标准与招标依据
                    </Text>
                    <Text
                      fontSize="11px"
                      color="neutral.400"
                      noOfLines={1}
                      display={{ base: "none", sm: "block" }}
                    >
                      口径 · 期望证据 · 招标原文
                    </Text>
                  </Flex>

                  <Flex align="center" gap={2} flexShrink={0}>
                    {tenderTrace.length > 0 && !criteriaOpen && (
                      <Button
                        size="xs"
                        variant="link"
                        color="primary.600"
                        fontSize="11px"
                        fontWeight="500"
                        rightIcon={<FiArrowUpRight size={11} />}
                        onClick={() => onTrace(tenderTrace, "tender")}
                      >
                        招标 P{tenderTrace[0].page}
                      </Button>
                    )}
                    <Button
                      size="xs"
                      variant="link"
                      color="neutral.500"
                      fontSize="11px"
                      fontWeight="500"
                      _hover={{ color: "primary.600" }}
                      onClick={() => setCriteriaOpen((v) => !v)}
                    >
                      {criteriaOpen ? "收起" : "展开"}
                    </Button>
                  </Flex>
                </Flex>

                <Collapse in={criteriaOpen} animateOpacity>
                  <Box
                    mt={2.5}
                    p={3}
                    borderRadius="lg"
                    bg="neutral.50"
                    border="1px solid"
                    borderColor="neutral.200"
                  >
                    <SimpleGrid columns={{ base: 1, sm: 2 }} spacing={3}>
                      <Box>
                        <Text
                          fontSize="10px"
                          fontWeight="600"
                          color="primary.600"
                          mb={0.5}
                        >
                          判定口径
                        </Text>
                        <Text
                          fontSize="12px"
                          color="neutral.700"
                          lineHeight="1.55"
                          whiteSpace="pre-wrap"
                        >
                          {item.requirement || "—"}
                        </Text>
                      </Box>
                      <Box
                        borderLeft={{ base: "none", sm: "1px solid" }}
                        borderColor="neutral.200"
                        pl={{ base: 0, sm: 3 }}
                      >
                        <Text
                          fontSize="10px"
                          fontWeight="600"
                          color="info.600"
                          mb={0.5}
                        >
                          期望证据
                        </Text>
                        <Text
                          fontSize="12px"
                          color="neutral.700"
                          lineHeight="1.55"
                          whiteSpace="pre-wrap"
                        >
                          {item.expected_evidence || "—"}
                        </Text>
                      </Box>
                    </SimpleGrid>

                    {(item.tender_quote || tenderTrace.length > 0) && (
                      <Flex
                        mt={2.5}
                        pt={2.5}
                        borderTop="1px solid"
                        borderColor="neutral.200"
                        align="flex-start"
                        justify="space-between"
                        gap={2}
                        flexWrap="wrap"
                      >
                        <Box flex={1} minW={0}>
                          <Text
                            fontSize="10px"
                            fontWeight="600"
                            color="neutral.600"
                            mb={0.5}
                          >
                            招标依据
                          </Text>
                          <Text
                            fontSize="12px"
                            color="neutral.700"
                            lineHeight="1.55"
                            whiteSpace="pre-wrap"
                          >
                            {item.tender_quote || "（招标文件对应位置）"}
                          </Text>
                        </Box>
                        {tenderTrace.length > 0 && (
                          <Button
                            size="xs"
                            variant="link"
                            color="primary.600"
                            fontSize="11px"
                            fontWeight="600"
                            mt={1}
                            flexShrink={0}
                            rightIcon={<FiArrowUpRight size={11} />}
                            onClick={() => onTrace(tenderTrace, "tender")}
                          >
                            查看原文 P{tenderTrace[0].page}
                          </Button>
                        )}
                      </Flex>
                    )}
                  </Box>
                </Collapse>
              </Box>
            </>
          )}

          {/* 5.5 AI 取证轨迹（单条检查项专属，默认折叠，方便事后复盘取证路径） */}
          {traces && traces.length > 0 && (
            <>
              <Box mx={3.5} borderTop="1px solid" borderColor="neutral.100" />
              <Box px={3.5} py={2.5}>
                <Flex align="center" justify="space-between" gap={2}>
                  <Flex
                    as="button"
                    type="button"
                    align="center"
                    gap={1.5}
                    minW={0}
                    flex={1}
                    textAlign="left"
                    cursor="pointer"
                    onClick={() => setTraceOpen((v) => !v)}
                    _hover={{ color: "workbench.text" }}
                    _focusVisible={{
                      outline: "2px solid",
                      outlineColor: "gold.400",
                      outlineOffset: "2px",
                      borderRadius: "sm",
                    }}
                  >
                    <Box
                      color="neutral.500"
                      flexShrink={0}
                      transform={traceOpen ? "rotate(90deg)" : undefined}
                      transition="transform 0.18s ease"
                    >
                      <FiChevronRight size={13} />
                    </Box>
                    <Text
                      fontSize="11px"
                      fontWeight="600"
                      color="primary.700"
                      flexShrink={0}
                    >
                      AI 取证轨迹（{traces.length} 步）
                    </Text>
                    <Text
                      fontSize="11px"
                      color="neutral.400"
                      noOfLines={1}
                      display={{ base: "none", sm: "block" }}
                    >
                      检索 · 工具调用 · 引文防幻觉校验
                    </Text>
                  </Flex>
                  <Button
                    size="xs"
                    variant="link"
                    color="neutral.500"
                    fontSize="11px"
                    fontWeight="500"
                    _hover={{ color: "primary.600" }}
                    onClick={() => setTraceOpen((v) => !v)}
                  >
                    {traceOpen ? "收起" : "展开"}
                  </Button>
                </Flex>
                <Collapse in={traceOpen} animateOpacity>
                  <Box mt={2.5}>
                    <ReviewTraceTimeline traces={traces} running={false} compact />
                  </Box>
                </Collapse>
              </Box>
            </>
          )}

          {/* 6. 底部人工复核操作坞（随裁决态切换语义底色：待处理=极浅海蓝、通过=极浅翠绿、驳回=极浅玫红） */}
          <Box
            bg={dockTheme.bg}
            borderTop="1px solid"
            borderColor={dockTheme.border}
            px={3.5}
            py={3}
            transition="background-color 0.2s ease, border-color 0.2s ease"
          >
            <Flex
              align="center"
              justify="space-between"
              gap={2}
              flexWrap="wrap"
              rowGap={2}
            >
              <Flex align="center" gap={2} flexWrap="wrap" minW={0}>
                <Text
                  fontSize="11px"
                  fontWeight="600"
                  color={dockTheme.labelColor}
                  flexShrink={0}
                >
                  人工复核
                </Text>
                <ReviewStatusButtons
                  value={item.review_status}
                  disabled={updating}
                  onChange={(status) => doUpdate(status)}
                />
              </Flex>

              <Flex align="center" gap={1} flexShrink={0}>
                <Button
                  size="xs"
                  variant="ghost"
                  color={hasNote ? "primary.600" : "neutral.600"}
                  bg={hasNote && !showNoteEditor ? "whiteAlpha.800" : undefined}
                  fontSize="11px"
                  fontWeight="500"
                  px={2}
                  h="26px"
                  leftIcon={
                    hasNote ? <FiEdit3 size={11} /> : <FiPlus size={11} />
                  }
                  _hover={{ bg: "white", color: "primary.600" }}
                  onClick={() => setNoteOpen((v) => !v)}
                >
                  {showNoteEditor ? "收起备注" : hasNote ? "已填备注" : "添加备注"}
                </Button>
                <Box h="14px" w="1px" bg={dockTheme.divider} mx={0.5} />
                <Tooltip label="带线索复检（可指定页码或线索说明后重审）">
                  <IconButton
                    aria-label="带线索复检"
                    icon={<FiRefreshCw />}
                    size="xs"
                    variant="ghost"
                    color="primary.600"
                    _hover={{ bg: "white" }}
                    onClick={() => onOpenRecheck(item)}
                  />
                </Tooltip>
                <Tooltip label="沉淀为企业审核规则">
                  <IconButton
                    aria-label="沉淀为规则"
                    icon={<FiFilePlus />}
                    size="xs"
                    variant="ghost"
                    color="gold.700"
                    _hover={{ bg: "white" }}
                    isLoading={savingRule}
                    onClick={doSaveRule}
                  />
                </Tooltip>
                {item.source === "user" && (
                  <Tooltip label="删除检查项">
                    <IconButton
                      aria-label="删除"
                      icon={<FiTrash2 />}
                      size="xs"
                      variant="ghost"
                      color="error.500"
                      _hover={{ bg: "white" }}
                      onClick={() => onDelete(item.id)}
                    />
                  </Tooltip>
                )}
              </Flex>
            </Flex>

            {/* 按需展开的审核备注 */}
            <Collapse in={showNoteEditor} animateOpacity>
              <Box mt={2}>
                <Textarea
                  size="sm"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  placeholder="填写人工复核意见（随复核状态一并保存）"
                  borderRadius="lg"
                  rows={2}
                  fontSize="12px"
                  bg="white"
                  borderColor="primary.200"
                  _hover={{ borderColor: "primary.300" }}
                  _focusVisible={{
                    bg: "white",
                    borderColor: "primary.600",
                    boxShadow: "0 0 0 1px var(--chakra-colors-primary-600)",
                  }}
                />
                {isNoteDirty && (
                  <Flex justify="flex-end" mt={1.5}>
                    <Button
                      size="xs"
                      bg="workbench.control"
                      color="workbench.paper"
                      borderRadius="md"
                      px={2.5}
                      isLoading={updating}
                      _hover={{ bg: "workbench.controlRaised" }}
                      onClick={() => doUpdate(item.review_status)}
                    >
                      保存备注
                    </Button>
                  </Flex>
                )}
              </Box>
            </Collapse>

            {/* 底部轻量化元信息 */}
            <Flex
              mt={2}
              align="center"
              justify="space-between"
              gap={2}
              flexWrap="wrap"
            >
              <Text fontSize="10px" color="workbench.muted">
                来源：{SOURCE_LABELS[item.source] || item.source}
                {item.reviewed_at
                  ? ` · 复核于 ${new Date(item.reviewed_at).toLocaleString()}`
                  : " · 尚未人工复核"}
                {item.is_user_edited ? " · 已人工编辑" : ""}
              </Text>
              {hasNote && !showNoteEditor && (
                <Text
                  fontSize="10px"
                  color="neutral.600"
                  noOfLines={1}
                  maxW="220px"
                >
                  备注：{note}
                </Text>
              )}
            </Flex>
          </Box>
        </Box>
      </Collapse>
    </Box>
  );
});

export default CheckItemCard;
