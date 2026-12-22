"use client";

/* Hallmark · component: review-agent-trace-panel (bid-audit V2) · genre: modern-minimal · theme: BidEngine deep-sea/gold
 * states: default · hover · focus-visible · active · running · empty · error · warning · done
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V5
 */

import React, { useEffect, useMemo, useRef, useState } from "react";
import {
  Badge,
  Box,
  Collapse,
  Flex,
  Icon,
  Spinner,
  Text,
  Tooltip,
} from "@chakra-ui/react";
import {
  FiAlertTriangle,
  FiBookOpen,
  FiCheckCircle,
  FiChevronDown,
  FiChevronUp,
  FiCpu,
  FiDatabase,
  FiFileText,
  FiLayers,
  FiSearch,
  FiShield,
  FiSliders,
} from "react-icons/fi";
import { ReviewAgentTraceItem } from "./types";

interface Props {
  traces: ReviewAgentTraceItem[];
  running: boolean;
  activeStage?: string;
  onJumpToItem?: (itemId: number) => void;
}

const NODE_META: Record<
  string,
  { label: string; icon: React.ElementType; color: string; bg: string }
> = {
  arithmetic_scan: {
    label: "算术验算",
    icon: FiSliders,
    color: "teal.700",
    bg: "teal.50",
  },
  extract_window: {
    label: "页窗抽取",
    icon: FiFileText,
    color: "teal.700",
    bg: "teal.50",
  },
  cluster_compare: {
    label: "聚类比对",
    icon: FiLayers,
    color: "teal.700",
    bg: "teal.50",
  },
  disambiguate: {
    label: "双轨消歧",
    icon: FiCpu,
    color: "primary.700",
    bg: "primary.50",
  },
  read_adjacent: {
    label: "追读相邻页",
    icon: FiBookOpen,
    color: "info.700",
    bg: "info.50",
  },
  procurement_match: {
    label: "采购对表",
    icon: FiDatabase,
    color: "teal.700",
    bg: "teal.50",
  },
  init_retrieve: {
    label: "首轮检索",
    icon: FiSearch,
    color: "primary.700",
    bg: "primary.50",
  },
  investigator: {
    label: "自主取证",
    icon: FiCpu,
    color: "primary.700",
    bg: "primary.50",
  },
  tool_call: {
    label: "工具调用",
    icon: FiDatabase,
    color: "info.700",
    bg: "info.50",
  },
  judge: {
    label: "终审判定",
    icon: FiShield,
    color: "gold.700",
    bg: "gold.50",
  },
  verify_citations: {
    label: "引文核验",
    icon: FiCheckCircle,
    color: "success.700",
    bg: "success.50",
  },
  hitl_gate: {
    label: "人工协同",
    icon: FiAlertTriangle,
    color: "warning.700",
    bg: "warning.50",
  },
};

const STAGE_FILTER_OPTIONS = [
  { key: "all", label: "全部轨迹" },
  { key: "consistency_scan", label: "一致性与算术复核" },
  { key: "agent_verdict", label: "智能取证判定" },
  { key: "recheck", label: "复检与恢复" },
] as const;

function statusBadgeMeta(status: string, running: boolean) {
  const eff = !running && status === "running" ? "done" : status;
  switch (eff) {
    case "running":
      return { label: "执行中", bg: "primary.50", color: "primary.700" };
    case "warning":
      return { label: "触发修正", bg: "warning.50", color: "warning.700" };
    case "error":
      return { label: "异常", bg: "error.50", color: "error.700" };
    default:
      return { label: "已完成", bg: "success.50", color: "success.700" };
  }
}

function formatClock(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString("zh-CN", {
    hour12: false,
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

export function ReviewTraceTimeline({
  traces,
  running,
  compact = false,
  onJumpToItem,
}: {
  traces: ReviewAgentTraceItem[];
  running: boolean;
  compact?: boolean;
  onJumpToItem?: (itemId: number) => void;
}) {
  if (traces.length === 0) {
    return (
      <Text fontSize="12px" color="neutral.400" py={2} textAlign="center">
        {running
          ? "AI 正在初始化取证上下文，步骤轨迹即将实时呈现…"
          : "暂无可展示的 AI 执行轨迹"}
      </Text>
    );
  }

  return (
    <Flex direction="column" gap={1.5}>
      {traces.map((tr) => {
        const meta = NODE_META[tr.node] || {
          label: tr.node || "执行步骤",
          icon: FiCpu,
          color: "primary.700",
          bg: "primary.50",
        };
        const st = statusBadgeMeta(tr.status, running);
        const isLiveStep = running && tr.status === "running";
        const pages = Array.isArray(tr.detail?.pages)
          ? (tr.detail?.pages as number[]).filter((p) => Number(p) > 0)
          : [];
        const citationErrors = Array.isArray(tr.detail?.citation_errors)
          ? (tr.detail?.citation_errors as string[])
          : [];

        return (
          <Flex
            key={`${tr.id}-${tr.step_key}`}
            align="flex-start"
            gap={2}
            px={2.5}
            py={compact ? 1.5 : 2}
            borderRadius="10px"
            bg={isLiveStep ? "primary.50" : "neutral.50"}
            border="1px solid"
            borderColor={isLiveStep ? "primary.200" : "neutral.100"}
            transition="background-color 0.16s ease, border-color 0.16s ease"
          >
            <Flex
              mt="2px"
              w="20px"
              h="20px"
              borderRadius="md"
              bg={meta.bg}
              color={meta.color}
              align="center"
              justify="center"
              flexShrink={0}
            >
              {isLiveStep ? (
                <Spinner size="xs" color="primary.600" />
              ) : (
                <Icon as={meta.icon} boxSize={3} />
              )}
            </Flex>
            <Box flex={1} minW={0}>
              <Flex align="center" gap={1.5} flexWrap="wrap">
                <Badge
                  variant="subtle"
                  bg={meta.bg}
                  color={meta.color}
                  fontSize="10px"
                  fontWeight={600}
                  borderRadius="full"
                  px={1.5}
                >
                  {meta.label}
                </Badge>
                {!compact && tr.item_title && (
                  <Tooltip
                    label={
                      tr.checklist_item_id > 0 && onJumpToItem
                        ? `点击定位检查项：${tr.item_title}`
                        : tr.item_title
                    }
                    hasArrow
                    openDelay={200}
                  >
                    {tr.checklist_item_id > 0 && onJumpToItem ? (
                      <Box
                        as="button"
                        type="button"
                        onClick={() => onJumpToItem(tr.checklist_item_id)}
                        fontSize="11px"
                        fontWeight={600}
                        color="workbench.text"
                        maxW="220px"
                        textAlign="left"
                        overflow="hidden"
                        textOverflow="ellipsis"
                        whiteSpace="nowrap"
                        cursor="pointer"
                        _hover={{
                          color: "primary.600",
                          textDecoration: "underline",
                        }}
                        _focusVisible={{
                          outline: "2px solid",
                          outlineColor: "gold.400",
                          outlineOffset: "2px",
                          borderRadius: "sm",
                        }}
                      >
                        {tr.item_title}
                      </Box>
                    ) : (
                      <Text
                        as="span"
                        fontSize="11px"
                        fontWeight={600}
                        color="workbench.text"
                        maxW="220px"
                        noOfLines={1}
                      >
                        {tr.item_title}
                      </Text>
                    )}
                  </Tooltip>
                )}
                <Text
                  fontSize="12px"
                  color="neutral.700"
                  lineHeight="1.45"
                  minW={0}
                  flex="1 1 200px"
                >
                  {tr.title}
                </Text>
              </Flex>
              {(pages.length > 0 || citationErrors.length > 0) && (
                <Flex mt={1} align="center" gap={1.5} flexWrap="wrap">
                  {pages.slice(0, 6).map((p) => (
                    <Box
                      key={p}
                      as="span"
                      fontSize="10px"
                      fontWeight={600}
                      px={1.5}
                      py="1px"
                      borderRadius="full"
                      bg="white"
                      border="1px solid"
                      borderColor="neutral.200"
                      color="primary.600"
                      style={{ fontVariantNumeric: "tabular-nums" }}
                    >
                      P{p}
                    </Box>
                  ))}
                  {citationErrors.length > 0 && (
                    <Text fontSize="11px" color="warning.700" noOfLines={1}>
                      {citationErrors[0]}
                    </Text>
                  )}
                </Flex>
              )}
            </Box>
            <Flex align="center" gap={1.5} flexShrink={0}>
              <Badge
                variant="subtle"
                bg={st.bg}
                color={st.color}
                fontSize="9px"
                borderRadius="full"
                px={1.5}
              >
                {st.label}
              </Badge>
              <Text
                fontSize="10px"
                color="neutral.400"
                style={{ fontVariantNumeric: "tabular-nums" }}
                display={{ base: "none", sm: "block" }}
              >
                {formatClock(tr.updated_at || tr.created_at)}
              </Text>
            </Flex>
          </Flex>
        );
      })}
    </Flex>
  );
}

export default function ReviewAgentTracePanel({
  traces,
  running,
  activeStage,
  onJumpToItem,
}: Props) {
  const userToggledRef = useRef(false);
  const [expanded, setExpanded] = useState<boolean>(running);
  const [stageFilter, setStageFilter] = useState<string>("all");
  const scrollRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (userToggledRef.current) return;
    setExpanded(running);
  }, [running]);

  const filtered = useMemo(() => {
    if (stageFilter === "all") return traces;
    if (stageFilter === "recheck") {
      return traces.filter(
        (t) => t.stage === "recheck" || t.stage === "resume",
      );
    }
    return traces.filter((t) => t.stage === stageFilter);
  }, [traces, stageFilter]);

  useEffect(() => {
    if (running && expanded && scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
    }
  }, [filtered.length, running, expanded]);

  const latest = traces[traces.length - 1];
  const runningSteps = traces.filter((t) => t.status === "running").length;

  return (
    <Box
      bg="workbench.paper"
      border="1px solid"
      borderColor={running ? "primary.200" : "workbench.line"}
      borderRadius="12px"
      overflow="hidden"
      flexShrink={0}
    >
      <Flex
        as="button"
        type="button"
        w="full"
        px={{ base: 3, md: 4 }}
        py={2}
        align="center"
        gap={2.5}
        bg={running ? "primary.50" : "workbench.paper"}
        cursor="pointer"
        textAlign="left"
        transition="background-color 0.16s ease"
        _hover={{ bg: running ? "primary.100" : "neutral.50" }}
        _focusVisible={{
          outline: "2px solid",
          outlineColor: "gold.400",
          outlineOffset: "-2px",
        }}
        onClick={() => {
          userToggledRef.current = true;
          setExpanded((v) => !v);
        }}
      >
        <Flex
          w="24px"
          h="24px"
          borderRadius="lg"
          bg="workbench.control"
          color="gold.400"
          align="center"
          justify="center"
          flexShrink={0}
        >
          {running ? <Spinner size="xs" color="gold.400" /> : <FiCpu size={13} />}
        </Flex>
        <Text
          fontSize="12px"
          fontWeight={700}
          color="workbench.text"
          flexShrink={0}
        >
          AI 取证与执行轨迹
        </Text>
        <Badge
          variant="subtle"
          bg={running ? "primary.100" : "neutral.100"}
          color={running ? "primary.700" : "neutral.600"}
          fontSize="10px"
          borderRadius="full"
          px={2}
          flexShrink={0}
          style={{ fontVariantNumeric: "tabular-nums" }}
        >
          {running
            ? `实时追踪 · ${traces.length} 步${runningSteps > 0 ? `（${runningSteps} 项进行中）` : ""}`
            : `共记录 ${traces.length} 步`}
        </Badge>
        {latest && (
          <Text
            fontSize="11px"
            color="neutral.500"
            noOfLines={1}
            minW={0}
            flex={1}
            display={{ base: "none", md: "block" }}
          >
            最新：{latest.item_title ? `${latest.item_title} · ` : ""}
            {latest.title}
          </Text>
        )}
        {!latest && activeStage && (
          <Text
            fontSize="11px"
            color="neutral.400"
            noOfLines={1}
            minW={0}
            flex={1}
            display={{ base: "none", md: "block" }}
          >
            等待 AI 取证节点推送过程事件…
          </Text>
        )}
        <Flex align="center" gap={1} color="neutral.500" flexShrink={0} ml="auto">
          <Text fontSize="11px" fontWeight={500}>
            {expanded ? "收起" : "展开查看"}
          </Text>
          <Icon as={expanded ? FiChevronUp : FiChevronDown} boxSize={3.5} />
        </Flex>
      </Flex>

      <Collapse in={expanded} animateOpacity>
        <Box
          borderTop="1px solid"
          borderColor="neutral.100"
          px={{ base: 3, md: 4 }}
          py={2.5}
          bg="white"
        >
          <Flex align="center" gap={1.5} mb={2} flexWrap="wrap">
            {STAGE_FILTER_OPTIONS.map((opt) => {
              const active = stageFilter === opt.key;
              return (
                <Badge
                  key={opt.key}
                  as="button"
                  type="button"
                  onClick={() => setStageFilter(opt.key)}
                  variant={active ? "solid" : "subtle"}
                  bg={active ? "workbench.control" : "neutral.100"}
                  color={active ? "workbench.paper" : "neutral.600"}
                  fontSize="10px"
                  fontWeight={600}
                  borderRadius="full"
                  px={2.5}
                  py={0.5}
                  cursor="pointer"
                  _hover={{ opacity: 0.88 }}
                  _focusVisible={{
                    outline: "2px solid",
                    outlineColor: "gold.400",
                    outlineOffset: "2px",
                  }}
                >
                  {opt.label}
                </Badge>
              );
            })}
          </Flex>
          <Box
            ref={scrollRef}
            maxH="250px"
            overflowY="auto"
            pr={1}
            className="thin-scrollbars"
          >
            <ReviewTraceTimeline
              traces={filtered}
              running={running}
              onJumpToItem={onJumpToItem}
            />
          </Box>
        </Box>
      </Collapse>
    </Box>
  );
}
