"use client";

/* Hallmark · component: blueprint-process-bar · genre: modern-minimal workbench · theme: chakra-smart-bid (preserved)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V5
 */

import React, { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import {
  Badge,
  Box,
  Button,
  Collapse,
  Flex,
  HStack,
  Icon,
  Progress,
  Spinner,
  Text,
  Textarea,
  VStack,
} from "@chakra-ui/react";
import {
  FiAlertCircle,
  FiCheckCircle,
  FiChevronDown,
  FiChevronUp,
  FiClock,
  FiCpu,
  FiDatabase,
  FiExternalLink,
  FiFileText,
  FiLayers,
  FiMessageSquare,
  FiRefreshCw,
  FiRotateCcw,
  FiSearch,
  FiSend,
  FiShield,
  FiSliders,
} from "react-icons/fi";
import type {
  V3BlueprintCoverageReport,
  V3BlueprintTraceItem,
} from "@/service/bid-analysis";

const NODE_META: Record<
  string,
  { label: string; icon: React.ElementType; color: string; bg: string }
> = {
  tender_inventory: {
    label: "招标清点",
    icon: FiSearch,
    color: "info.700",
    bg: "info.50",
  },
  skeleton_architect: {
    label: "骨架架构",
    icon: FiLayers,
    color: "primary.700",
    bg: "primary.50",
  },
  requirement_binder: {
    label: "需求与模板绑定",
    icon: FiFileText,
    color: "teal.700",
    bg: "teal.50",
  },
  material_precheck: {
    label: "素材库预检",
    icon: FiDatabase,
    color: "gold.700",
    bg: "gold.50",
  },
  blueprint_critic: {
    label: "覆盖率审计",
    icon: FiShield,
    color: "success.700",
    bg: "success.50",
  },
  refine_blueprint: {
    label: "对话微调",
    icon: FiSliders,
    color: "primary.700",
    bg: "primary.50",
  },
};

const PIPELINE_STAGES = [
  { key: "tender_inventory", label: "招标清点" },
  { key: "skeleton_architect", label: "骨架架构" },
  { key: "requirement_binder", label: "需求绑定" },
  { key: "material_precheck", label: "素材预检" },
  { key: "blueprint_critic", label: "覆盖审计" },
];

function traceStatusBadge(status: string, running: boolean) {
  const eff = !running && status === "running" ? "done" : status;
  if (eff === "running") {
    return { label: "进行中", bg: "primary.50", color: "primary.700" };
  }
  if (eff === "warning") {
    return { label: "自动修订", bg: "warning.50", color: "warning.700" };
  }
  if (eff === "error") {
    return { label: "异常", bg: "error.50", color: "error.700" };
  }
  return { label: "已完成", bg: "success.50", color: "success.700" };
}

function formatDurationSec(ms: number) {
  if (!Number.isFinite(ms) || ms <= 0) return "";
  const sec = ms / 1000;
  if (sec < 60) return `${sec.toFixed(1)}s`;
  const m = Math.floor(sec / 60);
  const s = Math.floor(sec % 60);
  return `${m}分${String(s).padStart(2, "0")}秒`;
}

function formatClock(sec: number) {
  const safe = Math.max(0, Math.floor(sec));
  const m = Math.floor(safe / 60);
  const s = safe % 60;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}

function formatTokenCount(n: number) {
  if (!Number.isFinite(n) || n <= 0) return "";
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`;
  return String(n);
}

/**
 * 统一的标书蓝图状态总览卡（1 合 1 紧凑结构）：
 * - 上行：规划过程状态 + 总耗时 + 模型与总 Token 用量（完成后不再重复渲染覆盖率数字）+ 展开执行细节
 * - 下行（可选，以 1px 细线分隔）：评分项覆盖 / 必交项覆盖 / 挂载格式模板 / 素材库预检 + 复核素材库
 */
export function BlueprintTracePanel({
  traces,
  running = false,
  failed = false,
  progress,
  startedAt,
  completedAt,
  modelName,
  langfuseTraceUrl,
  report,
  rechecking = false,
  onRecheckMaterials,
}: {
  traces: V3BlueprintTraceItem[];
  running?: boolean;
  failed?: boolean;
  progress?: number;
  startedAt?: string | null;
  completedAt?: string | null;
  modelName?: string;
  langfuseTraceUrl?: string;
  report?: V3BlueprintCoverageReport | null;
  rechecking?: boolean;
  onRecheckMaterials?: () => Promise<void>;
}) {
  const [expanded, setExpanded] = useState<boolean>(running || failed);
  const [openDetail, setOpenDetail] = useState<"scoring" | "materials" | null>(
    null,
  );
  const [nowTs, setNowTs] = useState<number>(() => Date.now());

  useEffect(() => {
    if (running) setExpanded(true);
  }, [running]);

  useEffect(() => {
    if (!running) return undefined;
    const timer = window.setInterval(() => setNowTs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [running]);

  const elapsedSec = useMemo(() => {
    if (!startedAt) return 0;
    const startMs = Date.parse(startedAt);
    if (!Number.isFinite(startMs)) return 0;
    const endMs =
      !running && completedAt && Number.isFinite(Date.parse(completedAt))
        ? Date.parse(completedAt)
        : nowTs;
    return Math.max(0, Math.floor((endMs - startMs) / 1000));
  }, [startedAt, completedAt, running, nowTs]);

  const effectiveProgress = useMemo(() => {
    if (typeof progress === "number" && progress >= 0) {
      return Math.min(100, Math.max(0, Math.round(progress)));
    }
    const maxTracePct = traces.reduce(
      (acc, tr) => Math.max(acc, Number(tr.progress || 0)),
      0,
    );
    if (maxTracePct > 0) return maxTracePct;
    return running ? 5 : 100;
  }, [progress, traces, running]);

  const telemetrySummary = useMemo(() => {
    let model = (modelName || "").trim();
    let inTokens = 0;
    let outTokens = 0;
    let traceUrl = (langfuseTraceUrl || "").trim();
    for (const tr of traces) {
      const d = tr.detail || {};
      if (!model && typeof d.model === "string" && d.model) model = d.model;
      if (
        !traceUrl &&
        typeof d.langfuse_trace_url === "string" &&
        d.langfuse_trace_url
      ) {
        traceUrl = d.langfuse_trace_url;
      }
      if (tr.status !== "running") {
        inTokens += Number(d.input_tokens || 0);
        outTokens += Number(d.output_tokens || 0);
      }
    }
    return { model, inTokens, outTokens, traceUrl };
  }, [traces, modelName, langfuseTraceUrl]);

  const stageStateMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const tr of traces) {
      if (tr.node) map.set(tr.node, tr.status);
    }
    return map;
  }, [traces]);

  const hasTraceSection = running || failed || traces.length > 0;
  const hasCoverageSection = !running && !failed && Boolean(report);
  if (!hasTraceSection && !hasCoverageSection) return null;

  const latest = traces[traces.length - 1];
  const scoringOk =
    !report ||
    report.scoring_total === 0 ||
    report.scoring_covered >= report.scoring_total;
  const missingMatCount = report?.materials_missing || 0;

  return (
    <Box
      bg="workbench.paper"
      border="1px solid"
      borderColor={
        failed ? "error.200" : running ? "primary.200" : "workbench.line"
      }
      borderRadius="12px"
      overflow="hidden"
    >
      {hasTraceSection && (
        <>
          <Flex
            as="button"
            type="button"
            w="full"
            px={4}
            py={2.5}
            align="center"
            gap={2.5}
            flexWrap="wrap"
            bg={failed ? "error.50" : running ? "primary.50" : "workbench.paper"}
            cursor="pointer"
            textAlign="left"
            transition="background-color 0.16s ease"
            _hover={{
              bg: failed ? "error.100" : running ? "primary.100" : "neutral.50",
            }}
            _focusVisible={{
              outline: "2px solid",
              outlineColor: "gold.400",
              outlineOffset: "-2px",
            }}
            onClick={() => setExpanded((v) => !v)}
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
              {running ? (
                <Spinner size="xs" color="gold.400" />
              ) : (
                <FiCpu size={13} />
              )}
            </Flex>
            <Text
              fontSize="12px"
              fontWeight={700}
              color="workbench.text"
              flexShrink={0}
            >
              AI 标书蓝图规划过程
            </Text>
            <Badge
              variant="subtle"
              bg={
                failed ? "error.100" : running ? "primary.100" : "neutral.100"
              }
              color={
                failed ? "error.700" : running ? "primary.700" : "neutral.600"
              }
              fontSize="10px"
              borderRadius="full"
              px={2}
              flexShrink={0}
              style={{ fontVariantNumeric: "tabular-nums" }}
            >
              {running
                ? `规划中 · ${effectiveProgress}%`
                : failed
                  ? `已中止 · ${traces.length} 步`
                  : `已完成 · ${traces.length} 步`}
            </Badge>
            {elapsedSec > 0 && (
              <HStack
                spacing={1}
                fontSize="11px"
                color="workbench.muted"
                flexShrink={0}
                style={{ fontVariantNumeric: "tabular-nums" }}
              >
                <Icon as={FiClock} boxSize={3} />
                <Text>
                  {running
                    ? `已耗时 ${formatClock(elapsedSec)}`
                    : `总耗时 ${formatClock(elapsedSec)}`}
                </Text>
              </HStack>
            )}

            {/* 进行中展示当前实时步骤文案；完成后改为展示模型与总 Token 用量（避免与下方覆盖率条重复） */}
            {running ? (
              latest && (
                <Text
                  fontSize="11px"
                  color="workbench.muted"
                  noOfLines={1}
                  minW={0}
                  flex={1}
                  display={{ base: "none", md: "block" }}
                >
                  {latest.title}
                </Text>
              )
            ) : (
              <HStack
                spacing={3}
                fontSize="11px"
                color="workbench.muted"
                flexWrap="wrap"
                style={{ fontVariantNumeric: "tabular-nums" }}
              >
                {telemetrySummary.model && (
                  <Text>模型：{telemetrySummary.model}</Text>
                )}
                {telemetrySummary.inTokens + telemetrySummary.outTokens > 0 && (
                  <Text>
                    Token 用量：输入 {formatTokenCount(telemetrySummary.inTokens)}{" "}
                    / 输出 {formatTokenCount(telemetrySummary.outTokens)}
                  </Text>
                )}
              </HStack>
            )}

            <Flex
              align="center"
              gap={1}
              color="workbench.muted"
              flexShrink={0}
              ml="auto"
            >
              <Text fontSize="11px" fontWeight={500}>
                {expanded ? "收起" : "展开执行细节"}
              </Text>
              <Icon as={expanded ? FiChevronUp : FiChevronDown} boxSize={3.5} />
            </Flex>
          </Flex>

          {running && (
            <Box
              px={4}
              pt={2.5}
              pb={2}
              bg="white"
              borderTop="1px solid"
              borderColor="primary.100"
            >
              <Flex
                align="center"
                justify="space-between"
                mb={1.5}
                gap={2}
                flexWrap="wrap"
              >
                <HStack spacing={2} flexWrap="wrap">
                  {PIPELINE_STAGES.map((st) => {
                    const stateVal = stageStateMap.get(st.key);
                    const isDone = stateVal === "done";
                    const isActive =
                      stateVal === "running" || stateVal === "warning";
                    return (
                      <Badge
                        key={st.key}
                        variant="subtle"
                        borderRadius="full"
                        px={2}
                        py="1px"
                        fontSize="10px"
                        bg={
                          isDone
                            ? "success.50"
                            : isActive
                              ? "primary.50"
                              : "neutral.100"
                        }
                        color={
                          isDone
                            ? "success.700"
                            : isActive
                              ? "primary.700"
                              : "neutral.500"
                        }
                        border="1px solid"
                        borderColor={
                          isDone
                            ? "success.200"
                            : isActive
                              ? "primary.200"
                              : "transparent"
                        }
                      >
                        {isDone ? "✓ " : isActive ? "● " : ""}
                        {st.label}
                      </Badge>
                    );
                  })}
                </HStack>
                <Text
                  fontSize="11px"
                  fontWeight="700"
                  color="primary.700"
                  style={{ fontVariantNumeric: "tabular-nums" }}
                >
                  {effectiveProgress}%
                </Text>
              </Flex>
              <Progress
                value={effectiveProgress}
                size="xs"
                borderRadius="full"
                colorScheme="blue"
                bg="neutral.100"
                isAnimated
                hasStripe={running}
              />
            </Box>
          )}

          <Collapse in={expanded} animateOpacity>
            <Box
              borderTop="1px solid"
              borderColor="neutral.100"
              px={4}
              py={3}
              bg="white"
            >
              {telemetrySummary.traceUrl && (
                <Flex mb={2.5} justify="flex-end">
                  <Button
                    as="a"
                    href={telemetrySummary.traceUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    size="xs"
                    variant="link"
                    color="primary.600"
                    rightIcon={<FiExternalLink />}
                  >
                    在 Langfuse 查看完整链路
                  </Button>
                </Flex>
              )}

              <Box maxH="260px" overflowY="auto" className="thin-scrollbars">
                {traces.length === 0 ? (
                  <Text
                    fontSize="12px"
                    color="workbench.muted"
                    textAlign="center"
                    py={2}
                  >
                    正在启动多阶段蓝图规划（招标清点 → 骨架架构 → 评分与模板绑定
                    → 素材预检 → 覆盖率审计）…
                  </Text>
                ) : (
                  <VStack align="stretch" spacing={1.5}>
                    {traces.map((tr, idx) => {
                      const meta = NODE_META[tr.node] || {
                        label: tr.node || "规划步骤",
                        icon: FiCheckCircle,
                        color: "primary.700",
                        bg: "primary.50",
                      };
                      const st = traceStatusBadge(tr.status, running);
                      const durMs = Number(tr.detail?.duration_ms || 0);
                      const stepInTok = Number(tr.detail?.input_tokens || 0);
                      const stepOutTok = Number(tr.detail?.output_tokens || 0);
                      const previewItems = Array.isArray(
                        tr.detail?.preview_items,
                      )
                        ? (tr.detail?.preview_items as string[]).filter(Boolean)
                        : [];

                      return (
                        <Flex
                          key={`${tr.step_key || idx}-${idx}`}
                          align="flex-start"
                          gap={2}
                          px={2.5}
                          py={2}
                          borderRadius="10px"
                          bg="neutral.50"
                          border="1px solid"
                          borderColor={
                            tr.status === "running" && running
                              ? "primary.200"
                              : "neutral.100"
                          }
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
                            {tr.status === "running" && running ? (
                              <Spinner size="xs" color={meta.color} />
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
                                borderRadius="full"
                                px={1.5}
                              >
                                {meta.label}
                              </Badge>
                              <Text
                                fontSize="12px"
                                color="workbench.text"
                                lineHeight="1.45"
                              >
                                {tr.title}
                              </Text>
                            </Flex>
                            {(durMs > 0 || stepInTok + stepOutTok > 0) && (
                              <HStack
                                mt={1}
                                spacing={2}
                                fontSize="10px"
                                color="workbench.muted"
                                style={{ fontVariantNumeric: "tabular-nums" }}
                              >
                                {durMs > 0 && (
                                  <Text>耗时 {formatDurationSec(durMs)}</Text>
                                )}
                                {stepInTok + stepOutTok > 0 && (
                                  <Text>
                                    Token ↑{formatTokenCount(stepInTok)} / ↓
                                    {formatTokenCount(stepOutTok)}
                                  </Text>
                                )}
                              </HStack>
                            )}
                            {previewItems.length > 0 && (
                              <Flex mt={1.5} gap={1} flexWrap="wrap">
                                {previewItems.map((item, i) => (
                                  <Box
                                    key={`${item}-${i}`}
                                    as="span"
                                    fontSize="10px"
                                    px={1.5}
                                    py="1px"
                                    borderRadius="md"
                                    bg="white"
                                    border="1px solid"
                                    borderColor="neutral.200"
                                    color="workbench.text"
                                  >
                                    {item}
                                  </Box>
                                ))}
                              </Flex>
                            )}
                          </Box>
                          <Badge
                            variant="subtle"
                            bg={st.bg}
                            color={st.color}
                            fontSize="10px"
                            borderRadius="full"
                            px={2}
                            flexShrink={0}
                          >
                            {st.label}
                          </Badge>
                        </Flex>
                      );
                    })}
                  </VStack>
                )}
              </Box>
            </Box>
          </Collapse>
        </>
      )}

      {hasCoverageSection && report && (
        <Box
          px={4}
          py={2.5}
          bg="white"
          borderTop={hasTraceSection ? "1px solid" : undefined}
          borderColor="neutral.100"
        >
          <Flex
            align={{ base: "flex-start", md: "center" }}
            justify="space-between"
            gap={2.5}
            flexWrap="wrap"
          >
            <HStack spacing={2} flexWrap="wrap">
              <Button
                size="xs"
                variant="ghost"
                px={2.5}
                h="26px"
                borderRadius="full"
                bg={scoringOk ? "success.50" : "warning.50"}
                color={scoringOk ? "success.700" : "warning.700"}
                _hover={{ bg: scoringOk ? "success.100" : "warning.100" }}
                leftIcon={
                  <Icon as={scoringOk ? FiCheckCircle : FiAlertCircle} />
                }
                rightIcon={
                  report.scoring_total > 0 ? (
                    <Icon
                      as={
                        openDetail === "scoring" ? FiChevronUp : FiChevronDown
                      }
                    />
                  ) : undefined
                }
                onClick={() =>
                  report.scoring_total > 0 &&
                  setOpenDetail((v) => (v === "scoring" ? null : "scoring"))
                }
                style={{ fontVariantNumeric: "tabular-nums" }}
              >
                评分项覆盖 {report.scoring_covered}/{report.scoring_total}
                {report.scoring_total > 0
                  ? `（${report.scoring_coverage_pct}%）`
                  : ""}
              </Button>

              {report.mandatory_total > 0 && (
                <Badge
                  px={2.5}
                  py={1}
                  borderRadius="full"
                  variant="subtle"
                  bg="primary.50"
                  color="primary.700"
                  fontSize="xs"
                  fontWeight="600"
                  style={{ fontVariantNumeric: "tabular-nums" }}
                >
                  必交项覆盖 {report.mandatory_covered}/{report.mandatory_total}
                </Badge>
              )}

              {report.format_templates_extracted > 0 && (
                <Badge
                  px={2.5}
                  py={1}
                  borderRadius="full"
                  variant="subtle"
                  bg="info.50"
                  color="info.700"
                  fontSize="xs"
                  fontWeight="600"
                  style={{ fontVariantNumeric: "tabular-nums" }}
                >
                  挂载原样格式模板 {report.format_templates_extracted} 份
                </Badge>
              )}

              {report.materials_total > 0 && (
                <Button
                  size="xs"
                  variant="ghost"
                  px={2.5}
                  h="26px"
                  borderRadius="full"
                  bg={missingMatCount === 0 ? "success.50" : "gold.50"}
                  color={missingMatCount === 0 ? "success.700" : "gold.800"}
                  _hover={{
                    bg: missingMatCount === 0 ? "success.100" : "gold.100",
                  }}
                  leftIcon={<Icon as={FiDatabase} />}
                  rightIcon={
                    <Icon
                      as={
                        openDetail === "materials" ? FiChevronUp : FiChevronDown
                      }
                    />
                  }
                  onClick={() =>
                    setOpenDetail((v) =>
                      v === "materials" ? null : "materials",
                    )
                  }
                  style={{ fontVariantNumeric: "tabular-nums" }}
                >
                  素材库预检：就绪 {report.materials_ready}
                  {missingMatCount > 0 ? ` · 待补传 ${missingMatCount}` : ""}
                </Button>
              )}
            </HStack>

            {report.materials_total > 0 && onRecheckMaterials && (
              <Button
                size="xs"
                variant="outline"
                h="26px"
                leftIcon={<FiRefreshCw />}
                isLoading={rechecking}
                loadingText="复核中"
                onClick={onRecheckMaterials}
              >
                复核素材库
              </Button>
            )}
          </Flex>

          <Collapse in={openDetail === "scoring"} animateOpacity>
            <Box
              mt={2.5}
              pt={2.5}
              borderTop="1px solid"
              borderColor="neutral.100"
              maxH="220px"
              overflowY="auto"
              className="thin-scrollbars"
            >
              <VStack align="stretch" spacing={1.5}>
                {(report.scoring_matrix || []).map((row) => (
                  <Flex
                    key={row.score_id}
                    align="center"
                    justify="space-between"
                    gap={3}
                    px={2.5}
                    py={1.5}
                    borderRadius="8px"
                    bg={row.covered ? "neutral.50" : "warning.50"}
                    fontSize="xs"
                  >
                    <HStack spacing={2} minW={0} flex={1}>
                      <Badge
                        variant="subtle"
                        colorScheme={row.covered ? "green" : "orange"}
                        flexShrink={0}
                      >
                        {row.score_id}
                      </Badge>
                      <Text
                        fontWeight="600"
                        color="workbench.text"
                        noOfLines={1}
                      >
                        {row.item}
                      </Text>
                      {row.score && (
                        <Text color="workbench.muted" flexShrink={0}>
                          {row.score}
                        </Text>
                      )}
                    </HStack>
                    <Text
                      color={row.covered ? "primary.700" : "warning.800"}
                      noOfLines={1}
                      maxW="45%"
                      textAlign="right"
                    >
                      {row.covered
                        ? row.node_titles.join("、")
                        : "暂未绑定章节"}
                    </Text>
                  </Flex>
                ))}
              </VStack>
            </Box>
          </Collapse>

          <Collapse in={openDetail === "materials"} animateOpacity>
            <Box
              mt={2.5}
              pt={2.5}
              borderTop="1px solid"
              borderColor="neutral.100"
            >
              {(report.missing_materials_summary || []).length === 0 ? (
                <Text fontSize="xs" color="success.700">
                  所有预检到的企业证明材料均已在素材库命中，撰写正文时将自动引用。
                </Text>
              ) : (
                <VStack align="stretch" spacing={2}>
                  <Flex
                    align="center"
                    justify="space-between"
                    gap={2}
                    flexWrap="wrap"
                  >
                    <Text fontSize="xs" color="workbench.muted">
                      以下证明材料暂未在企业素材库命中，建议前往素材库提前上传后点击“复核素材库”：
                    </Text>
                    <Button
                      as={Link}
                      href="/material"
                      target="_blank"
                      size="xs"
                      variant="link"
                      color="primary.600"
                    >
                      前往素材库补传 →
                    </Button>
                  </Flex>
                  <VStack
                    align="stretch"
                    spacing={1.5}
                    maxH="180px"
                    overflowY="auto"
                    className="thin-scrollbars"
                  >
                    {report.missing_materials_summary.map((item, idx) => (
                      <Flex
                        key={`${item.name}-${idx}`}
                        align="center"
                        justify="space-between"
                        gap={2}
                        px={2.5}
                        py={1.5}
                        borderRadius="8px"
                        bg="gold.50"
                        fontSize="xs"
                      >
                        <HStack spacing={2} minW={0}>
                          <Badge
                            colorScheme={item.mandatory ? "red" : "yellow"}
                            variant="subtle"
                          >
                            {item.mandatory ? "必交" : "建议"}
                          </Badge>
                          <Text
                            fontWeight="600"
                            color="workbench.text"
                            noOfLines={1}
                          >
                            {item.name}
                          </Text>
                        </HStack>
                        {item.node_title && (
                          <Text
                            color="workbench.muted"
                            noOfLines={1}
                            maxW="42%"
                          >
                            对应：{item.node_title}
                          </Text>
                        )}
                      </Flex>
                    ))}
                  </VStack>
                </VStack>
              )}
            </Box>
          </Collapse>
        </Box>
      )}
    </Box>
  );
}

export interface BlueprintRefineMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
}

const QUICK_REFINE_PROMPTS = [
  "按“商务标”与“技术标”两册重新组织一级大章",
  "细化技术方案子章节，确保覆盖高分评审要点",
  "精简非必交的 AI 建议小节，保持目录紧凑",
];

/**
 * 右侧 AI 蓝图微调对话卡片（宽屏占 1/3 随滚动停靠，窄屏/分屏自动回落至下方）。
 */
export function BlueprintRefinePanel({
  disabled,
  refining,
  undoing,
  canUndo,
  messages,
  onRefine,
  onUndo,
}: {
  disabled: boolean;
  refining: boolean;
  undoing: boolean;
  canUndo: boolean;
  messages: BlueprintRefineMessage[];
  onRefine: (instruction: string) => Promise<boolean>;
  onUndo: () => Promise<void>;
}) {
  const [instruction, setInstruction] = useState("");

  const submit = async () => {
    const trimmed = instruction.trim();
    if (!trimmed || disabled || refining) return;
    const ok = await onRefine(trimmed);
    if (ok) setInstruction("");
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    await submit();
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault();
      submit().catch(() => undefined);
    }
  };

  return (
    <Box
      bg="workbench.paper"
      border="1px solid"
      borderColor="workbench.line"
      borderRadius="12px"
      overflow="hidden"
      display="flex"
      flexDirection="column"
    >
      {/* 卡片顶栏 */}
      <Flex
        px={4}
        py={3}
        align="center"
        justify="space-between"
        gap={2}
        borderBottom="1px solid"
        borderColor="neutral.100"
        bg="workbench.paper"
      >
        <HStack spacing={2} minW={0}>
          <Flex
            w="26px"
            h="26px"
            borderRadius="8px"
            bg="workbench.control"
            color="gold.400"
            align="center"
            justify="center"
            flexShrink={0}
          >
            <Icon as={FiMessageSquare} boxSize={3.5} />
          </Flex>
          <Box minW={0}>
            <Text fontSize="sm" fontWeight="740" color="workbench.text" lineHeight="1.2">
              AI 蓝图微调
            </Text>
            <Text fontSize="11px" color="workbench.muted" mt="2px">
              对话调整目录结构，自动保持评分项覆盖
            </Text>
          </Box>
        </HStack>
        {canUndo && !disabled && (
          <Button
            type="button"
            size="xs"
            h="28px"
            variant="outline"
            leftIcon={<FiRotateCcw />}
            isLoading={undoing}
            loadingText="撤销"
            onClick={onUndo}
            flexShrink={0}
          >
            撤销
          </Button>
        )}
      </Flex>

      {/* 对话记录 / 引导快捷指令 */}
      <Box
        px={3.5}
        py={3}
        bg="white"
        maxH="320px"
        minH="132px"
        overflowY="auto"
        className="thin-scrollbars"
      >
        {messages.length > 0 ? (
          <VStack align="stretch" spacing={2.5}>
            {messages.map((msg) =>
              msg.role === "user" ? (
                <Flex key={msg.id} justify="flex-end">
                  <Box
                    maxW="88%"
                    px={3}
                    py={2}
                    borderRadius="10px 10px 2px 10px"
                    bg="primary.50"
                    border="1px solid"
                    borderColor="primary.100"
                    color="workbench.text"
                    fontSize="xs"
                    lineHeight="1.6"
                  >
                    {msg.content}
                  </Box>
                </Flex>
              ) : (
                <Flex key={msg.id} align="flex-start" gap={2}>
                  <Icon
                    as={FiCheckCircle}
                    color="success.600"
                    boxSize={3.5}
                    mt="3px"
                    flexShrink={0}
                  />
                  <Box
                    maxW="90%"
                    px={3}
                    py={2}
                    borderRadius="10px 10px 10px 2px"
                    bg="neutral.50"
                    border="1px solid"
                    borderColor="neutral.200"
                    color="workbench.text"
                    fontSize="xs"
                    lineHeight="1.6"
                  >
                    {msg.content}
                  </Box>
                </Flex>
              ),
            )}
            {refining && (
              <Flex align="center" gap={2} px={2} py={1}>
                <Spinner size="xs" color="primary.600" />
                <Text fontSize="xs" color="workbench.muted">
                  正在按指令调整目录并重算评分覆盖率…
                </Text>
              </Flex>
            )}
          </VStack>
        ) : (
          <VStack align="stretch" spacing={2}>
            <Text fontSize="xs" color="workbench.muted" lineHeight="1.65">
              {disabled
                ? "当前版本蓝图已用于创建投标书。如需继续通过对话调整，请点击右上角“重新生成”创建新版蓝图。"
                : "可以直接用自然语言拆分、合并或重组章节，也可以点选下方常用指令快速开始："}
            </Text>
            {!disabled && (
              <VStack align="stretch" spacing={1.5} pt={0.5}>
                {QUICK_REFINE_PROMPTS.map((tpl) => (
                  <Button
                    key={tpl}
                    type="button"
                    size="xs"
                    variant="ghost"
                    h="auto"
                    py={2}
                    px={2.5}
                    justifyContent="flex-start"
                    textAlign="left"
                    whiteSpace="normal"
                    lineHeight="1.45"
                    fontWeight="500"
                    color="primary.700"
                    bg="neutral.50"
                    border="1px solid"
                    borderColor="neutral.200"
                    borderRadius="8px"
                    isDisabled={refining}
                    _hover={{ bg: "primary.50", borderColor: "primary.200" }}
                    onClick={() => setInstruction(tpl)}
                  >
                    {tpl}
                  </Button>
                ))}
              </VStack>
            )}
          </VStack>
        )}
      </Box>

      {/* 输入与发送区 */}
      <Box
        px={3.5}
        py={3}
        borderTop="1px solid"
        borderColor="neutral.100"
        bg="workbench.paper"
      >
        <form onSubmit={handleSubmit}>
          <Textarea
            size="sm"
            rows={3}
            resize="none"
            bg="white"
            borderRadius="10px"
            fontSize="xs"
            lineHeight="1.6"
            value={instruction}
            isDisabled={disabled || refining}
            onChange={(e) => setInstruction(e.target.value)}
            onKeyDown={handleKeyDown}
            placeholder={
              disabled
                ? "请先重新生成新版蓝图后再微调"
                : "输入调整要求，如“把技术方案拆成架构设计、安全合规、实施交付三个子章”"
            }
            _focusVisible={{
              borderColor: "primary.500",
              boxShadow: "0 0 0 2px var(--chakra-colors-primary-100)",
            }}
          />
          <Flex mt={2} align="center" justify="space-between" gap={2}>
            <Text fontSize="11px" color="workbench.muted">
              {disabled ? "" : "Ctrl / ⌘ + Enter 发送"}
            </Text>
            <Button
              type="submit"
              size="sm"
              h="34px"
              px={4}
              bg="workbench.control"
              color="white"
              leftIcon={<FiSend />}
              isLoading={refining}
              loadingText="调整中"
              isDisabled={disabled || !instruction.trim()}
              _hover={{ bg: "workbench.controlRaised" }}
            >
              AI 微调
            </Button>
          </Flex>
        </form>
      </Box>
    </Box>
  );
}
