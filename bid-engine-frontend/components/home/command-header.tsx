"use client";

/* Hallmark · component: command-header · genre: modern-minimal · theme: deep-sea-workbench (preserved tokens)
 * 深海指挥顶栏：支持折叠/展开并持久化用户偏好（首次默认展开）；
 * 折叠态仅单行左右呈现问候语+AI徽标与实时态势摘要；展开态呈现完整周期切换与 4 槽遥测条。
 */
import { useEffect, useState } from "react";
import NextLink from "next/link";
import {
  Box,
  Flex,
  Grid,
  Heading,
  HStack,
  Icon,
  Link,
  Skeleton,
  Text,
} from "@chakra-ui/react";
import {
  FiActivity,
  FiAlertCircle,
  FiArrowUpRight,
  FiBell,
  FiChevronDown,
  FiChevronUp,
  FiLayers,
} from "react-icons/fi";
import { useReducedMotion } from "framer-motion";

import AIBadge from "@/components/common/ai-badge";
import type {
  HomeIntelStat,
  HomePeriod,
  HomeStatsSummary,
} from "@/service/home";
import SegmentedPills from "./segmented-pills";

const COLLAPSE_STORAGE_KEY = "bid_engine.home.command_header.collapsed";

export const PERIOD_OPTIONS: Array<{ key: HomePeriod; label: string }> = [
  { key: "today", label: "今日" },
  { key: "week", label: "近 7 天" },
  { key: "month", label: "本月" },
  { key: "year", label: "今年" },
];

export const PERIOD_LABELS: Record<HomePeriod, string> = {
  today: "今日",
  week: "近 7 天",
  month: "本月",
  year: "今年",
};

function getGreeting() {
  const hour = new Date().getHours();
  if (hour < 8) return "早上好";
  if (hour < 12) return "上午好";
  if (hour < 14) return "中午好";
  if (hour < 18) return "下午好";
  return "晚上好";
}

function buildStatusSummary(
  summary?: HomeStatsSummary,
  intelStat?: HomeIntelStat,
  loading?: boolean,
  failed?: boolean,
) {
  if (loading) return "正在同步工作区实时态势…";
  if (failed) return "部分实时态势加载异常，可点击下方重试。";
  const running = summary?.running_total ?? 0;
  const attention = summary?.action_required_total ?? 0;
  const unread = intelStat?.unread_alerts ?? 0;
  const parts: string[] = [];
  if (running > 0) parts.push(`${running} 项任务执行中`);
  if (attention > 0) parts.push(`${attention} 项待处理或存在风险`);
  if (unread > 0) parts.push(`${unread} 条未读招标提醒`);
  if (parts.length === 0) {
    return "当前无阻塞任务，可从下方业务链路继续推进投标工作。";
  }
  return `当前 ${parts.join("，")}。`;
}

export interface CommandHeaderProps {
  userName: string;
  period: HomePeriod;
  // eslint-disable-next-line no-unused-vars
  onPeriodChange: (next: HomePeriod) => void;
  summary?: HomeStatsSummary;
  intelStat?: HomeIntelStat;
  loading: boolean;
  failed: boolean;
  onFocusActiveWork: () => void;
}

export default function CommandHeader({
  userName,
  period,
  onPeriodChange,
  summary,
  intelStat,
  loading,
  failed,
  onFocusActiveWork,
}: CommandHeaderProps) {
  const reducedMotion = useReducedMotion();
  const [collapsed, setCollapsed] = useState(false);

  useEffect(() => {
    try {
      const saved = window.localStorage.getItem(COLLAPSE_STORAGE_KEY);
      if (saved === "1") setCollapsed(true);
    } catch {
      // 忽略本地存储不可用场景
    }
  }, []);

  const toggleCollapsed = () => {
    setCollapsed((prev) => {
      const next = !prev;
      try {
        window.localStorage.setItem(COLLAPSE_STORAGE_KEY, next ? "1" : "0");
      } catch {
        // 忽略本地存储写入失败
      }
      return next;
    });
  };

  const runningTotal = summary?.running_total ?? 0;
  const actionTotal = summary?.action_required_total ?? 0;
  const periodTotal = summary?.period_total ?? 0;
  const unreadAlerts = intelStat?.unread_alerts ?? 0;
  const summaryText = buildStatusSummary(summary, intelStat, loading, failed);

  const focusRing = {
    outline: "none",
    boxShadow: "0 0 0 2px var(--chakra-colors-gold-400)",
  };

  const collapseToggleButton = (
    <Box
      as="button"
      type="button"
      onClick={toggleCollapsed}
      aria-expanded={!collapsed}
      aria-label={collapsed ? "展开驾驶舱概览" : "收起驾驶舱概览"}
      display="inline-flex"
      alignItems="center"
      gap={1}
      minH="30px"
      px={2.5}
      borderRadius="full"
      border="none"
      bg="whiteAlpha.100"
      color="whiteAlpha.800"
      fontSize="xs"
      fontWeight="500"
      whiteSpace="nowrap"
      cursor="pointer"
      flexShrink={0}
      transition={
        reducedMotion ? "none" : "background-color 0.14s ease, color 0.14s ease"
      }
      _hover={{ bg: "whiteAlpha.200", color: "white" }}
      _active={{ transform: reducedMotion ? undefined : "scale(0.98)" }}
      _focusVisible={focusRing}
    >
      <Text as="span">{collapsed ? "展开" : "收起"}</Text>
      <Icon as={collapsed ? FiChevronDown : FiChevronUp} boxSize={3.5} />
    </Box>
  );

  return (
    <Box
      position="relative"
      overflow="hidden"
      borderRadius="20px"
      bg="workbench.control"
      color="white"
      border="1px solid"
      borderColor="primary.800"
      boxShadow="0 14px 36px rgba(11, 27, 43, 0.16)"
      sx={{
        backgroundImage:
          "linear-gradient(135deg, var(--chakra-colors-workbench-control) 0%, var(--chakra-colors-workbench-controlRaised) 62%, var(--chakra-colors-primary-700) 100%)",
      }}
    >
      {/* 顶部极细鎏金信号线 */}
      <Box
        aria-hidden
        position="absolute"
        top={0}
        left={0}
        right={0}
        h="2px"
        sx={{
          background:
            "linear-gradient(90deg, var(--chakra-colors-gold-500) 0%, var(--chakra-colors-primary-400) 55%, transparent 100%)",
        }}
      />
      {/* 极克制工程点阵底纹 */}
      <Box
        aria-hidden
        position="absolute"
        inset={0}
        opacity={0.14}
        pointerEvents="none"
        sx={{
          backgroundImage:
            "radial-gradient(var(--chakra-colors-whiteAlpha-400) 1px, transparent 1px)",
          backgroundSize: "20px 20px",
          maskImage: "linear-gradient(120deg, transparent 35%, black 100%)",
        }}
      />

      {collapsed ? (
        /* 折叠态：仅单行左右呈现问候语+AI徽标 与 实时态势摘要 + 展开按钮 */
        <Flex
          position="relative"
          px={{ base: 4, md: 6 }}
          py={3.5}
          align="center"
          justify="space-between"
          gap={4}
          wrap="wrap"
        >
          <HStack spacing={2.5} minW={0}>
            <Heading
              as="h1"
              fontSize={{ base: "md", md: "lg" }}
              fontWeight="750"
              letterSpacing="-0.02em"
              lineHeight="1.2"
              color="white"
              overflowWrap="anywhere"
            >
              {getGreeting()}，{userName || "用户"}
            </Heading>
            <AIBadge />
          </HStack>

          <Flex
            align="center"
            gap={3}
            minW={0}
            ml={{ base: 0, md: "auto" }}
            wrap="wrap"
          >
            <Text
              fontSize="sm"
              color="whiteAlpha.800"
              lineHeight="1.4"
              sx={{ fontVariantNumeric: "tabular-nums" }}
            >
              {summaryText}
            </Text>
            {collapseToggleButton}
          </Flex>
        </Flex>
      ) : (
        <>
          {/* 展开态上半部：问候与态势 + 周期切换 + 收起按钮 */}
          <Box
            position="relative"
            px={{ base: 4, md: 6 }}
            pt={{ base: 4, md: 5 }}
            pb={4}
          >
            <Grid
              templateColumns={{
                base: "minmax(0, 1fr)",
                lg: "minmax(0, 1fr) auto",
              }}
              alignItems={{ base: "start", lg: "center" }}
              gap={{ base: 4, lg: 6 }}
            >
              <Box minW={0}>
                <HStack spacing={2} mb={1.5}>
                  <Box
                    aria-hidden
                    w="7px"
                    h="7px"
                    borderRadius="full"
                    bg={runningTotal > 0 ? "gold.400" : "success.400"}
                    flexShrink={0}
                  />
                  <Text
                    fontFamily="mono"
                    fontSize="11px"
                    letterSpacing="0.1em"
                    textTransform="uppercase"
                    color="whiteAlpha.700"
                    noOfLines={1}
                  >
                    BidEngine Cockpit · 标擎驾驶舱
                  </Text>
                </HStack>

                <Flex align="center" gap={2.5} wrap="wrap">
                  <Heading
                    as="h1"
                    fontSize={{ base: "xl", md: "2xl" }}
                    fontWeight="750"
                    letterSpacing="-0.03em"
                    lineHeight="1.2"
                    color="white"
                    overflowWrap="anywhere"
                  >
                    {getGreeting()}，{userName || "用户"}
                  </Heading>
                  <AIBadge />
                </Flex>

                <Text
                  mt={1.5}
                  fontSize="sm"
                  color="whiteAlpha.800"
                  lineHeight="1.5"
                  sx={{ fontVariantNumeric: "tabular-nums" }}
                >
                  {summaryText}
                </Text>
              </Box>

              <Flex
                align="center"
                gap={2.5}
                wrap="wrap"
                justify={{ base: "flex-start", lg: "flex-end" }}
              >
                <SegmentedPills
                  options={PERIOD_OPTIONS}
                  value={period}
                  onChange={onPeriodChange}
                  ariaLabel="统计周期"
                  surface="dark"
                  size="md"
                />
                {collapseToggleButton}
              </Flex>
            </Grid>
          </Box>

          {/* 底沿 4 槽全局态势遥测条 */}
          <Grid
            position="relative"
            templateColumns={{
              base: "repeat(2, minmax(0, 1fr))",
              md: "repeat(4, minmax(0, 1fr))",
            }}
            borderTop="1px solid"
            borderColor="whiteAlpha.100"
            bg="blackAlpha.200"
            sx={{ fontVariantNumeric: "tabular-nums" }}
          >
            {/* 槽 1：执行中任务 */}
            <Box
              as="button"
              type="button"
              textAlign="left"
              px={{ base: 4, md: 5 }}
              py={3}
              borderRight="1px solid"
              borderBottom={{ base: "1px solid", md: "none" }}
              borderColor="whiteAlpha.100"
              transition={
                reducedMotion ? "none" : "background-color 0.14s ease"
              }
              _hover={{ bg: "whiteAlpha.100" }}
              _focusVisible={focusRing}
              onClick={onFocusActiveWork}
            >
              <HStack spacing={1.5} color="whiteAlpha.700" fontSize="xs">
                <Icon as={FiActivity} color="primary.300" boxSize={3.5} />
                <Text noOfLines={1}>执行中任务</Text>
              </HStack>
              <Flex mt={1} align="baseline" gap={2}>
                {loading ? (
                  <Skeleton
                    h="24px"
                    w="44px"
                    startColor="whiteAlpha.200"
                    endColor="whiteAlpha.300"
                  />
                ) : (
                  <Text
                    fontFamily="mono"
                    fontSize="xl"
                    fontWeight="700"
                    color="white"
                    lineHeight="1.1"
                  >
                    {failed ? "—" : runningTotal}
                  </Text>
                )}
                <Text fontSize="11px" color="whiteAlpha.600" noOfLines={1}>
                  {runningTotal > 0 ? "点击定位进度" : "实时队列"}
                </Text>
              </Flex>
            </Box>

            {/* 槽 2：待处理与风险 */}
            <Box
              as="button"
              type="button"
              textAlign="left"
              px={{ base: 4, md: 5 }}
              py={3}
              borderRight={{ base: "none", md: "1px solid" }}
              borderBottom={{ base: "1px solid", md: "none" }}
              borderColor="whiteAlpha.100"
              transition={
                reducedMotion ? "none" : "background-color 0.14s ease"
              }
              _hover={{ bg: "whiteAlpha.100" }}
              _focusVisible={focusRing}
              onClick={onFocusActiveWork}
            >
              <HStack spacing={1.5} color="whiteAlpha.700" fontSize="xs">
                <Icon
                  as={FiAlertCircle}
                  color={actionTotal > 0 ? "gold.400" : "whiteAlpha.600"}
                  boxSize={3.5}
                />
                <Text noOfLines={1}>待处理与风险</Text>
              </HStack>
              <Flex mt={1} align="baseline" gap={2}>
                {loading ? (
                  <Skeleton
                    h="24px"
                    w="44px"
                    startColor="whiteAlpha.200"
                    endColor="whiteAlpha.300"
                  />
                ) : (
                  <Text
                    fontFamily="mono"
                    fontSize="xl"
                    fontWeight="700"
                    color={actionTotal > 0 ? "gold.300" : "white"}
                    lineHeight="1.1"
                  >
                    {failed ? "—" : actionTotal}
                  </Text>
                )}
                <Text fontSize="11px" color="whiteAlpha.600" noOfLines={1}>
                  失败 / 待确认 / 告警
                </Text>
              </Flex>
            </Box>

            {/* 槽 3：周期累计推进 */}
            <Box
              px={{ base: 4, md: 5 }}
              py={3}
              borderRight="1px solid"
              borderColor="whiteAlpha.100"
            >
              <HStack spacing={1.5} color="whiteAlpha.700" fontSize="xs">
                <Icon as={FiLayers} color="whiteAlpha.600" boxSize={3.5} />
                <Text noOfLines={1}>{PERIOD_LABELS[period]}累计推进</Text>
              </HStack>
              <Flex mt={1} align="baseline" gap={2}>
                {loading ? (
                  <Skeleton
                    h="24px"
                    w="44px"
                    startColor="whiteAlpha.200"
                    endColor="whiteAlpha.300"
                  />
                ) : (
                  <Text
                    fontFamily="mono"
                    fontSize="xl"
                    fontWeight="700"
                    color="white"
                    lineHeight="1.1"
                  >
                    {failed ? "—" : periodTotal}
                  </Text>
                )}
                <Text fontSize="11px" color="whiteAlpha.600" noOfLines={1}>
                  项目与评标会话
                </Text>
              </Flex>
            </Box>

            {/* 槽 4：未读情报提醒（直达未读抽屉） */}
            <Link
              as={NextLink}
              href="/intel/subscriptions?open_alerts=1"
              display="block"
              px={{ base: 4, md: 5 }}
              py={3}
              textDecoration="none"
              transition={
                reducedMotion ? "none" : "background-color 0.14s ease"
              }
              _hover={{ bg: "whiteAlpha.100", textDecoration: "none" }}
              _focusVisible={focusRing}
            >
              <Flex align="center" justify="space-between" gap={2}>
                <HStack
                  spacing={1.5}
                  color="whiteAlpha.700"
                  fontSize="xs"
                  minW={0}
                >
                  <Icon
                    as={FiBell}
                    color={unreadAlerts > 0 ? "gold.400" : "whiteAlpha.600"}
                    boxSize={3.5}
                  />
                  <Text noOfLines={1}>未读情报提醒</Text>
                </HStack>
                <Icon
                  as={FiArrowUpRight}
                  color="whiteAlpha.600"
                  boxSize={3.5}
                  flexShrink={0}
                />
              </Flex>
              <Flex mt={1} align="baseline" gap={2}>
                {loading ? (
                  <Skeleton
                    h="24px"
                    w="44px"
                    startColor="whiteAlpha.200"
                    endColor="whiteAlpha.300"
                  />
                ) : (
                  <Text
                    fontFamily="mono"
                    fontSize="xl"
                    fontWeight="700"
                    color={unreadAlerts > 0 ? "gold.300" : "white"}
                    lineHeight="1.1"
                  >
                    {failed ? "—" : unreadAlerts}
                  </Text>
                )}
                <Text fontSize="11px" color="whiteAlpha.600" noOfLines={1}>
                  {unreadAlerts > 0 ? "点击直达未读" : "暂无未读"}
                </Text>
              </Flex>
            </Link>
          </Grid>
        </>
      )}
    </Box>
  );
}
