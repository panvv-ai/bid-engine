"use client";

/* Hallmark · component: usage-telemetry · genre: modern-minimal · theme: deep-sea-workbench (preserved tokens)
 * 个人使用监控区：
 * 1) 近期工作活跃趋势（原生 SVG 堆叠柱状图，支持近 7 天 / 近 30 天切换 + 内联精确读数条，无溢出浮层）
 * 2) 投标推进漏斗（5 级阶梯进度条：寻标收藏 → 招标解析 → 标书生成 → 标书审核 → 导出成稿，支持周期 / 累计切换）
 */
import { type ReactNode, useMemo, useState } from "react";
import {
  Box,
  Button,
  Flex,
  Heading,
  HStack,
  Icon,
  Skeleton,
  Stack,
  Text,
  VStack,
} from "@chakra-ui/react";
import { FiBarChart2, FiFilter, FiRefreshCw } from "react-icons/fi";
import { useReducedMotion } from "framer-motion";

import type {
  HomeFunnelCounts,
  HomePeriod,
  HomeTelemetryData,
  HomeTrendPoint,
} from "@/service/home";
import { PERIOD_LABELS } from "./command-header";
import SegmentedPills from "./segmented-pills";

const SERIES_META = [
  {
    key: "bid_analysis" as const,
    label: "招标解析",
    cssVar: "var(--chakra-colors-primary-600)",
    dotBg: "primary.600",
  },
  {
    key: "bid_generation" as const,
    label: "标书生成",
    cssVar: "var(--chakra-colors-primary-400)",
    dotBg: "primary.400",
  },
  {
    key: "bid_review" as const,
    label: "标书审核",
    cssVar: "var(--chakra-colors-success-500)",
    dotBg: "success.500",
  },
  {
    key: "bid_ask" as const,
    label: "评标问标",
    cssVar: "var(--chakra-colors-gold-500)",
    dotBg: "gold.500",
  },
];

function formatShortDate(isoDate: string) {
  const parts = isoDate.split("-");
  if (parts.length !== 3) return isoDate;
  return `${parts[1]}-${parts[2]}`;
}

function ActivityTrendCard({
  trend,
  trendDays,
  // eslint-disable-next-line no-unused-vars
  onTrendDaysChange,
  loading,
  error,
  onRetry,
}: {
  trend: HomeTrendPoint[];
  trendDays: 7 | 30;
  // eslint-disable-next-line no-unused-vars
  onTrendDaysChange: (days: 7 | 30) => void;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
}) {
  const reducedMotion = useReducedMotion();
  const [hoveredIdx, setHoveredIdx] = useState<number | null>(null);

  const stats = useMemo(() => {
    const total = trend.reduce((sum, p) => sum + p.total, 0);
    const activeDays = trend.filter((p) => p.total > 0).length;
    const maxVal = Math.max(1, ...trend.map((p) => p.total));
    const avg = trend.length > 0 ? (total / trend.length).toFixed(1) : "0.0";
    return { total, activeDays, maxVal, avg };
  }, [trend]);

  const activePoint =
    hoveredIdx !== null && trend[hoveredIdx] ? trend[hoveredIdx] : null;

  // SVG 坐标系（宽 420，高 156，留白清晰）
  const W = 420;
  const H = 156;
  const padL = 26;
  const padR = 8;
  const padT = 12;
  const padB = 26;
  const plotW = W - padL - padR;
  const plotH = H - padT - padB;
  const count = Math.max(1, trend.length);
  const slotW = plotW / count;
  const barW = Math.max(4, Math.min(26, slotW * 0.58));

  const xLabelIndices = useMemo(() => {
    if (trend.length <= 7) {
      return new Set(trend.map((_, idx) => idx));
    }
    const last = trend.length - 1;
    return new Set([
      0,
      Math.floor(last * 0.25),
      Math.floor(last * 0.5),
      Math.floor(last * 0.75),
      last,
    ]);
  }, [trend]);

  const yTicks = [stats.maxVal, Math.ceil(stats.maxVal / 2), 0];

  let chartBody: ReactNode;
  if (loading) {
    chartBody = <Skeleton h="156px" borderRadius="10px" />;
  } else if (error) {
    chartBody = (
      <Flex
        h="156px"
        align="center"
        justify="center"
        direction="column"
        gap={2}
        color="workbench.muted"
      >
        <Text fontSize="xs">活跃趋势加载失败</Text>
        <Button
          size="xs"
          variant="outline"
          leftIcon={<FiRefreshCw />}
          onClick={onRetry}
        >
          重试
        </Button>
      </Flex>
    );
  } else {
    chartBody = (
      <Box w="full" overflow="hidden">
        <svg
          viewBox={`0 0 ${W} ${H}`}
          width="100%"
          height="156"
          role="img"
          aria-label={`近 ${trendDays} 天个人工作活跃趋势柱状图`}
          onMouseLeave={() => setHoveredIdx(null)}
        >
          {/* 水平基线与 Y 轴刻度 */}
          {yTicks.map((tick, idx) => {
            const y = padT + (idx / 2) * plotH;
            return (
              <g key={`${tick}-${idx}`}>
                <line
                  x1={padL}
                  x2={W - padR}
                  y1={y}
                  y2={y}
                  stroke="var(--chakra-colors-workbench-line)"
                  strokeDasharray={idx === 2 ? undefined : "3 3"}
                  strokeWidth="1"
                />
                <text
                  x={padL - 6}
                  y={y + 3.5}
                  textAnchor="end"
                  fontSize="10"
                  fill="var(--chakra-colors-workbench-muted)"
                  fontFamily="monospace"
                >
                  {tick}
                </text>
              </g>
            );
          })}

          {/* 每日堆叠柱体 */}
          {trend.map((pt, idx) => {
            const cx = padL + idx * slotW + slotW / 2;
            const x = cx - barW / 2;
            const isHovered = hoveredIdx === idx;
            let accY = padT + plotH;

            const segments = SERIES_META.map((s) => {
              const val = pt[s.key];
              if (val <= 0) return null;
              const segH = Math.max(2, (val / stats.maxVal) * plotH);
              accY -= segH;
              return {
                key: s.key,
                y: accY,
                h: segH,
                fill: s.cssVar,
              };
            }).filter(Boolean) as Array<{
              key: string;
              y: number;
              h: number;
              fill: string;
            }>;

            return (
              <g
                key={pt.date}
                style={{ cursor: "pointer" }}
                onMouseEnter={() => setHoveredIdx(idx)}
              >
                {/* 透明交互热区 */}
                <rect
                  x={padL + idx * slotW}
                  y={padT}
                  width={slotW}
                  height={plotH + padB}
                  fill={
                    isHovered
                      ? "var(--chakra-colors-primary-50)"
                      : "transparent"
                  }
                  rx="4"
                />

                {/* 零值微基座点 */}
                {segments.length === 0 ? (
                  <rect
                    x={x}
                    y={padT + plotH - 2}
                    width={barW}
                    height={2}
                    rx="1"
                    fill="var(--chakra-colors-neutral-200)"
                  />
                ) : (
                  segments.map((seg, sIdx) => (
                    <rect
                      key={seg.key}
                      x={x}
                      y={seg.y}
                      width={barW}
                      height={seg.h}
                      rx={sIdx === segments.length - 1 ? 3 : 0}
                      fill={seg.fill}
                      opacity={hoveredIdx === null || isHovered ? 1 : 0.45}
                      style={{
                        transition: reducedMotion
                          ? "none"
                          : "opacity 0.14s ease",
                      }}
                    />
                  ))
                )}

                {/* X 轴日期刻度 */}
                {xLabelIndices.has(idx) ? (
                  <text
                    x={cx}
                    y={H - 8}
                    textAnchor="middle"
                    fontSize="10"
                    fontWeight={isHovered ? "700" : "400"}
                    fill={
                      isHovered
                        ? "var(--chakra-colors-workbench-text)"
                        : "var(--chakra-colors-workbench-muted)"
                    }
                    fontFamily="monospace"
                  >
                    {formatShortDate(pt.date)}
                  </text>
                ) : null}
              </g>
            );
          })}
        </svg>
      </Box>
    );
  }

  return (
    <Box
      minW={0}
      p={{ base: 4, md: 5 }}
      borderRadius="16px"
      bg="workbench.paper"
      border="1px solid"
      borderColor="workbench.line"
    >
      <Flex align="center" justify="space-between" gap={2} wrap="wrap">
        <HStack spacing={2}>
          <Icon as={FiBarChart2} color="primary.600" boxSize={4} />
          <Heading
            as="h2"
            fontSize="md"
            fontWeight="750"
            color="workbench.text"
          >
            近期工作活跃趋势
          </Heading>
        </HStack>

        <SegmentedPills
          options={[
            { key: 7 as const, label: "近 7 天" },
            { key: 30 as const, label: "近 30 天" },
          ]}
          value={trendDays}
          onChange={(days) => {
            setHoveredIdx(null);
            onTrendDaysChange(days);
          }}
          ariaLabel="活跃趋势时间范围"
        />
      </Flex>

      {/* 顶部 3 项等宽指标摘要 */}
      <Flex
        mt={3}
        gap={4}
        wrap="wrap"
        sx={{ fontVariantNumeric: "tabular-nums" }}
      >
        <Box>
          <Text fontSize="11px" color="workbench.muted">
            活跃天数
          </Text>
          {loading ? (
            <Skeleton mt={1} h="20px" w="52px" />
          ) : (
            <Text
              fontFamily="mono"
              fontSize="md"
              fontWeight="750"
              color="workbench.text"
            >
              {stats.activeDays}
              <Text
                as="span"
                fontSize="xs"
                fontWeight="500"
                color="workbench.muted"
              >
                {" "}
                / {trendDays} 天
              </Text>
            </Text>
          )}
        </Box>
        <Box>
          <Text fontSize="11px" color="workbench.muted">
            周期更新总计
          </Text>
          {loading ? (
            <Skeleton mt={1} h="20px" w="44px" />
          ) : (
            <Text
              fontFamily="mono"
              fontSize="md"
              fontWeight="750"
              color="workbench.text"
            >
              {stats.total}
              <Text
                as="span"
                fontSize="xs"
                fontWeight="500"
                color="workbench.muted"
              >
                {" "}
                项
              </Text>
            </Text>
          )}
        </Box>
        <Box>
          <Text fontSize="11px" color="workbench.muted">
            日均推进
          </Text>
          {loading ? (
            <Skeleton mt={1} h="20px" w="44px" />
          ) : (
            <Text
              fontFamily="mono"
              fontSize="md"
              fontWeight="750"
              color="workbench.text"
            >
              {stats.avg}
              <Text
                as="span"
                fontSize="xs"
                fontWeight="500"
                color="workbench.muted"
              >
                {" "}
                项/天
              </Text>
            </Text>
          )}
        </Box>
      </Flex>

      {/* 悬停读数条（内联防截断，适配 320px 窄屏） */}
      <Flex
        mt={3}
        px={2.5}
        py={1.5}
        minH="28px"
        borderRadius="8px"
        bg="workbench.canvas"
        align="center"
        justify="space-between"
        gap={2}
        fontSize="11px"
        color="workbench.muted"
        sx={{ fontVariantNumeric: "tabular-nums" }}
      >
        {activePoint ? (
          <>
            <Text fontFamily="mono" fontWeight="700" color="workbench.text">
              {activePoint.date} · 共 {activePoint.total} 项
            </Text>
            <Text noOfLines={1}>
              解析 {activePoint.bid_analysis} · 写标{" "}
              {activePoint.bid_generation} · 审标 {activePoint.bid_review} ·
              问标 {activePoint.bid_ask}
            </Text>
          </>
        ) : (
          <Text noOfLines={1}>
            将鼠标移至柱状条上方，查看当日各模块产出明细
          </Text>
        )}
      </Flex>

      {/* 原生 SVG 堆叠柱状图 */}
      <Box mt={2.5}>{chartBody}</Box>

      {/* 底部图例 */}
      <Flex mt={2} gap={3.5} wrap="wrap">
        {SERIES_META.map((s) => (
          <HStack key={s.key} spacing={1.5}>
            <Box w="8px" h="8px" borderRadius="2px" bg={s.dotBg} />
            <Text fontSize="11px" color="workbench.muted">
              {s.label}
            </Text>
          </HStack>
        ))}
      </Flex>
    </Box>
  );
}

function BidPipelineFunnelCard({
  period,
  funnelPeriod,
  funnelAllTime,
  loading,
  error,
  onRetry,
}: {
  period: HomePeriod;
  funnelPeriod?: HomeFunnelCounts;
  funnelAllTime?: HomeFunnelCounts;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
}) {
  const reducedMotion = useReducedMotion();
  const [scope, setScope] = useState<"period" | "all">("period");

  const activeData = scope === "period" ? funnelPeriod : funnelAllTime;
  const stages = useMemo(
    () => [
      {
        step: "01",
        label: "寻标收藏",
        value: activeData?.intel_favorites ?? 0,
        barBg: "primary.300",
      },
      {
        step: "02",
        label: "招标解析",
        value: activeData?.bid_analysis ?? 0,
        barBg: "primary.500",
      },
      {
        step: "03",
        label: "标书生成",
        value: activeData?.bid_generation ?? 0,
        barBg: "primary.600",
      },
      {
        step: "04",
        label: "标书审核",
        value: activeData?.bid_review ?? 0,
        barBg: "success.500",
      },
      {
        step: "05",
        label: "导出成稿",
        value: activeData?.exports ?? 0,
        barBg: "gold.500",
      },
    ],
    [activeData],
  );

  const maxCount = Math.max(1, ...stages.map((s) => s.value));
  const periodSum =
    (funnelPeriod?.intel_favorites ?? 0) +
    (funnelPeriod?.bid_analysis ?? 0) +
    (funnelPeriod?.bid_generation ?? 0) +
    (funnelPeriod?.bid_review ?? 0) +
    (funnelPeriod?.exports ?? 0);
  const allTimeSum =
    (funnelAllTime?.intel_favorites ?? 0) +
    (funnelAllTime?.bid_analysis ?? 0) +
    (funnelAllTime?.bid_generation ?? 0) +
    (funnelAllTime?.bid_review ?? 0) +
    (funnelAllTime?.exports ?? 0);

  let funnelBody: ReactNode;
  if (loading) {
    funnelBody = (
      <Stack spacing={3}>
        {[0, 1, 2, 3, 4].map((idx) => (
          <Skeleton key={idx} h="34px" borderRadius="8px" />
        ))}
      </Stack>
    );
  } else if (error) {
    funnelBody = (
      <Flex
        minH="160px"
        align="center"
        justify="center"
        direction="column"
        gap={2}
        color="workbench.muted"
      >
        <Text fontSize="xs">推进漏斗加载失败</Text>
        <Button
          size="xs"
          variant="outline"
          leftIcon={<FiRefreshCw />}
          onClick={onRetry}
        >
          重试
        </Button>
      </Flex>
    );
  } else {
    funnelBody = (
      <VStack
        spacing={3}
        align="stretch"
        sx={{ fontVariantNumeric: "tabular-nums" }}
      >
        {stages.map((stage, idx) => {
          const prevVal = idx > 0 ? stages[idx - 1].value : null;
          let ratioText = "—";
          if (idx === 0) {
            ratioText = "起点";
          } else if (prevVal && prevVal > 0) {
            ratioText = `${Math.min(999, Math.round((stage.value / prevVal) * 100))}%`;
          }
          const widthPct =
            stage.value > 0
              ? Math.max(8, Math.round((stage.value / maxCount) * 100))
              : 0;

          return (
            <Box key={stage.step}>
              <Flex align="center" justify="space-between" mb={1} gap={2}>
                <HStack spacing={2} minW={0}>
                  <Text
                    fontFamily="mono"
                    fontSize="11px"
                    fontWeight="700"
                    color="workbench.muted"
                  >
                    {stage.step}
                  </Text>
                  <Text
                    fontSize="xs"
                    fontWeight="650"
                    color="workbench.text"
                    noOfLines={1}
                  >
                    {stage.label}
                  </Text>
                </HStack>

                <HStack spacing={2.5} flexShrink={0}>
                  <Text fontSize="11px" color="workbench.muted">
                    {idx === 0 ? ratioText : `较上步 ${ratioText}`}
                  </Text>
                  <Text
                    fontFamily="mono"
                    fontSize="sm"
                    fontWeight="750"
                    color="workbench.text"
                    minW="28px"
                    textAlign="right"
                  >
                    {stage.value}
                  </Text>
                </HStack>
              </Flex>

              <Box
                h="8px"
                w="full"
                borderRadius="full"
                bg="workbench.canvas"
                overflow="hidden"
              >
                <Box
                  h="full"
                  w={`${widthPct}%`}
                  borderRadius="full"
                  bg={stage.barBg}
                  transition={reducedMotion ? "none" : "width 0.25s ease-out"}
                />
              </Box>
            </Box>
          );
        })}

        {scope === "period" && periodSum === 0 && allTimeSum > 0 ? (
          <Flex
            mt={1}
            pt={2.5}
            borderTop="1px dashed"
            borderColor="workbench.line"
            align="center"
            justify="space-between"
            gap={2}
          >
            <Text fontSize="xs" color="workbench.muted">
              {PERIOD_LABELS[period]}暂无新增推进记录
            </Text>
            <Button
              size="xs"
              variant="link"
              color="primary.600"
              onClick={() => setScope("all")}
            >
              切至“历史累计”查看 →
            </Button>
          </Flex>
        ) : null}
      </VStack>
    );
  }

  return (
    <Box
      minW={0}
      p={{ base: 4, md: 5 }}
      borderRadius="16px"
      bg="workbench.paper"
      border="1px solid"
      borderColor="workbench.line"
    >
      <Flex align="center" justify="space-between" gap={2} wrap="wrap">
        <HStack spacing={2}>
          <Icon as={FiFilter} color="gold.600" boxSize={4} />
          <Heading
            as="h2"
            fontSize="md"
            fontWeight="750"
            color="workbench.text"
          >
            投标推进漏斗
          </Heading>
        </HStack>

        <SegmentedPills<"period" | "all">
          options={[
            { key: "period", label: PERIOD_LABELS[period] },
            { key: "all", label: "历史累计" },
          ]}
          value={scope}
          onChange={setScope}
          ariaLabel="推进漏斗统计范围"
        />
      </Flex>

      <Text mt={1} fontSize="xs" color="workbench.muted">
        从寻标收藏到最终导出成稿的真实流转规模
      </Text>

      <Box mt={4}>{funnelBody}</Box>
    </Box>
  );
}

export interface UsageTelemetryProps {
  period: HomePeriod;
  trendDays: 7 | 30;
  // eslint-disable-next-line no-unused-vars
  onTrendDaysChange: (days: 7 | 30) => void;
  data?: HomeTelemetryData;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
}

export default function UsageTelemetry({
  period,
  trendDays,
  onTrendDaysChange,
  data,
  loading,
  error,
  onRetry,
}: UsageTelemetryProps) {
  return (
    <VStack spacing={4} align="stretch" minW={0}>
      <ActivityTrendCard
        trend={data?.trend || []}
        trendDays={trendDays}
        onTrendDaysChange={onTrendDaysChange}
        loading={loading}
        error={error}
        onRetry={onRetry}
      />
      <BidPipelineFunnelCard
        period={period}
        funnelPeriod={data?.funnel_period}
        funnelAllTime={data?.funnel_all_time}
        loading={loading}
        error={error}
        onRetry={onRetry}
      />
    </VStack>
  );
}
