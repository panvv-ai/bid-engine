"use client";

/* Hallmark · component: module-pipeline · genre: modern-minimal · theme: deep-sea-workbench (preserved tokens)
 * 投标业务链路容器：支持折叠/展开并持久化用户偏好（首次默认展开）；
 * 展开态呈现完整 6 张详情卡片；折叠态一行紧凑渲染 6 个小卡片。
 */
import { type ReactNode, useEffect, useState } from "react";
import NextLink from "next/link";
import {
  Badge,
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
  FiArrowUpRight,
  FiChevronDown,
  FiChevronUp,
  FiCompass,
  FiEdit3,
  FiFileText,
  FiFolder,
  FiLayers,
  FiMessageSquare,
  FiShield,
} from "react-icons/fi";
import { useReducedMotion } from "framer-motion";

import type {
  HomeIntelStat,
  HomeModuleKey,
  HomeModuleStat,
  HomePeriod,
} from "@/service/home";
import { HOME_MODULES, MATERIAL_LINKS } from "@/app/(main)/home-modules.mjs";
import { PERIOD_LABELS } from "./command-header";

const COLLAPSE_STORAGE_KEY = "bid_engine.home.module_pipeline.collapsed";

export type ModuleDefinition = {
  id: string;
  step: string;
  label: string;
  shortHint: string;
  statKey?: HomeModuleKey;
  unit?: string;
  href?: string;
};

const MODULE_DEFINITIONS = HOME_MODULES as ModuleDefinition[];

const MODULE_ICONS: Record<string, typeof FiFileText> = {
  tender_intelligence: FiCompass,
  bid_ask: FiMessageSquare,
  bid_analysis: FiFileText,
  bid_generation: FiEdit3,
  bid_review: FiShield,
  material: FiFolder,
};

const FOCUS_RING = {
  outline: "none",
  boxShadow: "0 0 0 2px var(--chakra-colors-gold-500)",
};

/* ==================== 展开态卡片 ==================== */

function IntelPipelineCard({
  definition,
  intelStat,
  loading,
  failed,
}: {
  definition: ModuleDefinition;
  intelStat?: HomeIntelStat;
  loading: boolean;
  failed: boolean;
}) {
  const reducedMotion = useReducedMotion();
  const IconComp = MODULE_ICONS[definition.id] || FiCompass;
  const subMetrics = [
    {
      label: "今日新增",
      value: intelStat?.today_new ?? 0,
      href: "/intel?collect_within=1",
      highlight: false,
      title: "查看今日新增采集公告",
    },
    {
      label: "未读提醒",
      value: intelStat?.unread_alerts ?? 0,
      href: "/intel/subscriptions?open_alerts=1",
      highlight: (intelStat?.unread_alerts ?? 0) > 0,
      title: "打开全部未读订阅提醒",
    },
    {
      label: "启用订阅",
      value: intelStat?.subscription_count ?? 0,
      href: "/intel/subscriptions",
      highlight: false,
      title: "管理我的招标订阅",
    },
  ];

  return (
    <Box
      minW={0}
      minH={{ base: "auto", xl: "122px" }}
      display="flex"
      flexDirection="column"
      justifyContent="space-between"
      p={3.5}
      borderRadius="12px"
      bg="neutral.50"
      border="1px solid"
      borderColor="workbench.line"
      transition={
        reducedMotion
          ? "none"
          : "border-color 0.14s ease, background-color 0.14s ease, box-shadow 0.14s ease"
      }
      _hover={{
        bg: "workbench.paper",
        borderColor: "primary.300",
        boxShadow: "0 4px 14px rgba(11, 27, 43, 0.06)",
      }}
    >
      <Link
        as={NextLink}
        href={definition.href || "/intel"}
        display="flex"
        alignItems="center"
        justifyContent="space-between"
        gap={2}
        textDecoration="none"
        borderRadius="8px"
        _hover={{ textDecoration: "none", color: "primary.600" }}
        _focusVisible={FOCUS_RING}
      >
        <HStack spacing={2} minW={0}>
          <Flex
            w="28px"
            h="28px"
            align="center"
            justify="center"
            borderRadius="8px"
            bg="primary.50"
            color="primary.600"
            flexShrink={0}
          >
            <Icon as={IconComp} boxSize={3.5} />
          </Flex>
          <HStack spacing={1.5} minW={0}>
            <Text
              fontFamily="mono"
              fontSize="10px"
              fontWeight="700"
              color="workbench.muted"
            >
              {definition.step}
            </Text>
            <Text
              fontSize="sm"
              fontWeight="700"
              color="workbench.text"
              noOfLines={1}
            >
              {definition.label}
            </Text>
          </HStack>
        </HStack>
        <Icon
          as={FiArrowUpRight}
          boxSize={4}
          color="workbench.muted"
          flexShrink={0}
        />
      </Link>

      <Grid
        mt={3}
        templateColumns="repeat(3, minmax(0, 1fr))"
        gap={1.5}
        sx={{ fontVariantNumeric: "tabular-nums" }}
      >
        {subMetrics.map((metric) => (
          <Link
            key={metric.label}
            as={NextLink}
            href={metric.href}
            title={metric.title}
            minH="46px"
            px={1}
            py={1.5}
            borderRadius="9px"
            border="1px solid"
            borderColor={metric.highlight ? "error.200" : "workbench.line"}
            bg={metric.highlight ? "error.50" : "workbench.paper"}
            display="flex"
            flexDirection="column"
            justifyContent="center"
            alignItems="center"
            textDecoration="none"
            transition={
              reducedMotion
                ? "none"
                : "border-color 0.14s ease, background-color 0.14s ease"
            }
            _hover={{
              textDecoration: "none",
              borderColor: metric.highlight ? "error.400" : "primary.400",
              bg: metric.highlight ? "error.100" : "primary.50",
            }}
            _focusVisible={FOCUS_RING}
          >
            {loading ? (
              <Skeleton h="18px" w="24px" borderRadius="sm" />
            ) : (
              <Text
                fontFamily="mono"
                fontSize="md"
                fontWeight="750"
                lineHeight="1.1"
                color={metric.highlight ? "error.700" : "workbench.text"}
              >
                {failed ? "—" : metric.value}
              </Text>
            )}
            <Text
              mt={0.5}
              fontSize="11px"
              color={metric.highlight ? "error.700" : "workbench.muted"}
              whiteSpace="nowrap"
            >
              {metric.label}
            </Text>
          </Link>
        ))}
      </Grid>
    </Box>
  );
}

function MaterialPipelineCard({
  definition,
  stat,
  loading,
  failed,
}: {
  definition: ModuleDefinition;
  stat?: HomeModuleStat;
  loading: boolean;
  failed: boolean;
}) {
  const reducedMotion = useReducedMotion();
  const IconComp = MODULE_ICONS[definition.id] || FiFolder;

  return (
    <Box
      minW={0}
      minH={{ base: "auto", xl: "122px" }}
      display="flex"
      flexDirection="column"
      justifyContent="space-between"
      p={3.5}
      borderRadius="12px"
      bg="neutral.50"
      border="1px solid"
      borderColor="workbench.line"
      transition={
        reducedMotion
          ? "none"
          : "border-color 0.14s ease, background-color 0.14s ease, box-shadow 0.14s ease"
      }
      _hover={{
        bg: "workbench.paper",
        borderColor: "primary.300",
        boxShadow: "0 4px 14px rgba(11, 27, 43, 0.06)",
      }}
    >
      <Flex align="center" justify="space-between" gap={2}>
        <HStack spacing={2} minW={0}>
          <Flex
            w="28px"
            h="28px"
            align="center"
            justify="center"
            borderRadius="8px"
            bg="primary.50"
            color="primary.600"
            flexShrink={0}
          >
            <Icon as={IconComp} boxSize={3.5} />
          </Flex>
          <HStack spacing={1.5} minW={0}>
            <Text
              fontFamily="mono"
              fontSize="10px"
              fontWeight="700"
              color="workbench.muted"
            >
              {definition.step}
            </Text>
            <Text
              fontSize="sm"
              fontWeight="700"
              color="workbench.text"
              noOfLines={1}
            >
              {definition.label}
            </Text>
          </HStack>
        </HStack>

        {loading ? (
          <Skeleton h="18px" w="32px" borderRadius="sm" />
        ) : (
          <Text
            fontFamily="mono"
            fontSize="sm"
            fontWeight="700"
            color="workbench.muted"
            sx={{ fontVariantNumeric: "tabular-nums" }}
          >
            {failed ? "—" : (stat?.count ?? 0)}
          </Text>
        )}
      </Flex>

      <Grid
        mt={3}
        templateColumns="repeat(3, minmax(0, 1fr))"
        gap={1.5}
        sx={{ fontVariantNumeric: "tabular-nums" }}
      >
        {MATERIAL_LINKS.map(({ id, label, href }) => (
          <Link
            key={id}
            as={NextLink}
            href={href}
            minH="46px"
            px={1}
            py={1.5}
            borderRadius="9px"
            border="1px solid"
            borderColor="workbench.line"
            bg="workbench.paper"
            display="flex"
            flexDirection="column"
            justifyContent="center"
            alignItems="center"
            textDecoration="none"
            transition={
              reducedMotion
                ? "none"
                : "border-color 0.14s ease, background-color 0.14s ease"
            }
            _hover={{
              textDecoration: "none",
              borderColor: "primary.400",
              bg: "primary.50",
            }}
            _focusVisible={FOCUS_RING}
          >
            {loading ? (
              <Skeleton h="18px" w="22px" borderRadius="sm" />
            ) : (
              <Text
                fontFamily="mono"
                fontSize="md"
                fontWeight="750"
                lineHeight="1.1"
                color="workbench.text"
              >
                {failed ? "—" : (stat?.breakdown?.[id] ?? 0)}
              </Text>
            )}
            <Text
              mt={0.5}
              fontSize="11px"
              color="workbench.muted"
              whiteSpace="nowrap"
            >
              {label}
            </Text>
          </Link>
        ))}
      </Grid>
    </Box>
  );
}

function WorkflowPipelineCard({
  definition,
  stat,
  period,
  loading,
  failed,
}: {
  definition: ModuleDefinition;
  stat?: HomeModuleStat;
  period: HomePeriod;
  loading: boolean;
  failed: boolean;
}) {
  const reducedMotion = useReducedMotion();
  const IconComp = MODULE_ICONS[definition.id] || FiFileText;
  const count = stat?.count ?? 0;
  const running = stat?.running_count ?? 0;
  const attention = stat?.attention_count ?? 0;
  const nonRunningAttention = Math.max(0, attention - running);

  let statusBadge: ReactNode = null;
  if (running > 0) {
    statusBadge = (
      <Badge
        flexShrink={0}
        px={2}
        py={0.5}
        borderRadius="full"
        fontSize="11px"
        bg="primary.100"
        color="primary.700"
        whiteSpace="nowrap"
      >
        {running} 运行中
      </Badge>
    );
  } else if (nonRunningAttention > 0) {
    statusBadge = (
      <Badge
        flexShrink={0}
        px={2}
        py={0.5}
        borderRadius="full"
        fontSize="11px"
        bg="warning.100"
        color="warning.800"
        whiteSpace="nowrap"
      >
        {nonRunningAttention} 待处理
      </Badge>
    );
  }

  return (
    <Link
      as={NextLink}
      href={definition.href || "/"}
      minW={0}
      minH={{ base: "auto", xl: "122px" }}
      display="flex"
      flexDirection="column"
      justifyContent="space-between"
      p={3.5}
      borderRadius="12px"
      bg="neutral.50"
      border="1px solid"
      borderColor="workbench.line"
      textDecoration="none"
      transition={
        reducedMotion
          ? "none"
          : "transform 0.14s ease, border-color 0.14s ease, box-shadow 0.14s ease, background-color 0.14s ease"
      }
      _hover={{
        textDecoration: "none",
        borderColor: "primary.500",
        bg: "primary.50",
        boxShadow: "0 6px 16px rgba(11, 27, 43, 0.08)",
        transform: reducedMotion ? undefined : "translateY(-1px)",
        "& .pipe-arrow": {
          color: "primary.600",
          transform: reducedMotion ? undefined : "translate(1px, -1px)",
        },
      }}
      _active={{ transform: reducedMotion ? undefined : "translateY(0)" }}
      _focusVisible={FOCUS_RING}
    >
      <Flex align="center" justify="space-between" gap={2}>
        <HStack spacing={2} minW={0}>
          <Flex
            w="28px"
            h="28px"
            align="center"
            justify="center"
            borderRadius="8px"
            bg={definition.id === "bid_ask" ? "gold.50" : "primary.50"}
            color={definition.id === "bid_ask" ? "gold.700" : "primary.600"}
            flexShrink={0}
          >
            <Icon as={IconComp} boxSize={3.5} />
          </Flex>
          <HStack spacing={1.5} minW={0}>
            <Text
              fontFamily="mono"
              fontSize="10px"
              fontWeight="700"
              color="workbench.muted"
            >
              {definition.step}
            </Text>
            <Text
              fontSize="sm"
              fontWeight="700"
              color="workbench.text"
              noOfLines={1}
            >
              {definition.label}
            </Text>
          </HStack>
        </HStack>
        <Icon
          as={FiArrowUpRight}
          className="pipe-arrow"
          boxSize={4}
          color="workbench.muted"
          flexShrink={0}
          transition={
            reducedMotion ? "none" : "transform 0.14s ease, color 0.14s ease"
          }
        />
      </Flex>

      <Flex
        mt={3}
        align="flex-end"
        justify="space-between"
        gap={2}
        sx={{ fontVariantNumeric: "tabular-nums" }}
      >
        <Box minW={0}>
          {loading ? (
            <Skeleton h="26px" w="48px" borderRadius="md" />
          ) : (
            <HStack spacing={1.5} align="baseline">
              <Text
                fontFamily="mono"
                fontSize="2xl"
                fontWeight="800"
                lineHeight="1"
                color="workbench.text"
              >
                {failed ? "—" : count}
              </Text>
              <Text fontSize="11px" color="workbench.muted" whiteSpace="nowrap">
                {PERIOD_LABELS[period]}
                {definition.unit || "项"}
              </Text>
            </HStack>
          )}
          <Text mt={1} fontSize="11px" color="workbench.muted" noOfLines={1}>
            {definition.shortHint}
          </Text>
        </Box>

        {statusBadge}
      </Flex>
    </Link>
  );
}

/* ==================== 折叠态：单行 6 个紧凑小卡片 ==================== */

function CompactMiniCard({
  definition,
  stat,
  intelStat,
  loading,
  failed,
}: {
  definition: ModuleDefinition;
  stat?: HomeModuleStat;
  intelStat?: HomeIntelStat;
  loading: boolean;
  failed: boolean;
}) {
  const reducedMotion = useReducedMotion();
  const IconComp = MODULE_ICONS[definition.id] || FiFileText;
  const isIntel = definition.id === "tender_intelligence";
  const isMaterial = definition.id === "material";
  const href = isMaterial
    ? "/material/qualification"
    : definition.href || "/intel";

  const unread = intelStat?.unread_alerts ?? 0;
  const running = stat?.running_count ?? 0;
  const primaryValue = isIntel
    ? (intelStat?.today_new ?? 0)
    : (stat?.count ?? 0);

  let rightMeta: ReactNode;
  if (loading) {
    rightMeta = <Skeleton h="18px" w="28px" borderRadius="sm" />;
  } else if (isIntel && unread > 0) {
    rightMeta = (
      <Badge
        px={1.5}
        py={0.5}
        borderRadius="full"
        fontSize="10px"
        fontFamily="mono"
        bg="error.50"
        color="error.700"
        whiteSpace="nowrap"
      >
        未读 {unread}
      </Badge>
    );
  } else {
    rightMeta = (
      <HStack spacing={1} flexShrink={0}>
        {running > 0 ? (
          <Box
            aria-hidden
            w="6px"
            h="6px"
            borderRadius="full"
            bg="primary.500"
          />
        ) : null}
        <Text
          fontFamily="mono"
          fontSize="sm"
          fontWeight="750"
          color="workbench.text"
        >
          {failed ? "—" : primaryValue}
        </Text>
      </HStack>
    );
  }

  return (
    <Link
      as={NextLink}
      href={href}
      minW={0}
      minH="48px"
      px={3}
      py={2.5}
      borderRadius="11px"
      bg="neutral.50"
      border="1px solid"
      borderColor="workbench.line"
      display="flex"
      alignItems="center"
      justifyContent="space-between"
      gap={2}
      textDecoration="none"
      sx={{ fontVariantNumeric: "tabular-nums" }}
      transition={
        reducedMotion
          ? "none"
          : "border-color 0.14s ease, background-color 0.14s ease"
      }
      _hover={{
        textDecoration: "none",
        bg: "primary.50",
        borderColor: "primary.400",
      }}
      _active={{ transform: reducedMotion ? undefined : "translateY(1px)" }}
      _focusVisible={FOCUS_RING}
    >
      <HStack spacing={2} minW={0}>
        <Flex
          w="26px"
          h="26px"
          align="center"
          justify="center"
          borderRadius="7px"
          bg={definition.id === "bid_ask" ? "gold.50" : "primary.50"}
          color={definition.id === "bid_ask" ? "gold.700" : "primary.600"}
          flexShrink={0}
        >
          <Icon as={IconComp} boxSize={3.5} />
        </Flex>
        <Text
          fontSize="xs"
          fontWeight="700"
          color="workbench.text"
          noOfLines={1}
        >
          {definition.label}
        </Text>
      </HStack>

      {rightMeta}
    </Link>
  );
}

export interface ModulePipelineProps {
  modules?: Record<HomeModuleKey, HomeModuleStat>;
  intelStat?: HomeIntelStat;
  period: HomePeriod;
  loading: boolean;
  failed: boolean;
}

export default function ModulePipeline({
  modules,
  intelStat,
  period,
  loading,
  failed,
}: ModulePipelineProps) {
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

  return (
    <Box
      p={{ base: 4, md: 5 }}
      borderRadius="16px"
      bg="workbench.paper"
      border="1px solid"
      borderColor="workbench.line"
    >
      <Flex align="center" justify="space-between" mb={3.5} gap={3} wrap="wrap">
        <HStack spacing={2}>
          <Icon as={FiLayers} color="primary.600" boxSize={4} />
          <Heading
            as="h2"
            fontSize="md"
            fontWeight="750"
            color="workbench.text"
          >
            投标业务链路
          </Heading>
        </HStack>

        <HStack spacing={3}>
          <Text fontSize="xs" color="workbench.muted">
            统计周期 · {PERIOD_LABELS[period]}
          </Text>
          <Box
            as="button"
            type="button"
            onClick={toggleCollapsed}
            aria-expanded={!collapsed}
            aria-label={collapsed ? "展开业务链路详情" : "收起业务链路"}
            display="inline-flex"
            alignItems="center"
            gap={1}
            minH="28px"
            px={2.5}
            borderRadius="full"
            border="none"
            bg="workbench.canvas"
            color="workbench.muted"
            fontSize="xs"
            fontWeight="500"
            whiteSpace="nowrap"
            cursor="pointer"
            transition={
              reducedMotion
                ? "none"
                : "background-color 0.14s ease, color 0.14s ease"
            }
            _hover={{ bg: "neutral.200", color: "workbench.text" }}
            _active={{ transform: reducedMotion ? undefined : "scale(0.98)" }}
            _focusVisible={FOCUS_RING}
          >
            <Text as="span">{collapsed ? "展开" : "收起"}</Text>
            <Icon as={collapsed ? FiChevronDown : FiChevronUp} boxSize={3.5} />
          </Box>
        </HStack>
      </Flex>

      {collapsed ? (
        <Grid
          templateColumns={{
            base: "repeat(2, minmax(0, 1fr))",
            sm: "repeat(3, minmax(0, 1fr))",
            lg: "repeat(6, minmax(0, 1fr))",
          }}
          gap={2.5}
        >
          {MODULE_DEFINITIONS.map((definition) => (
            <CompactMiniCard
              key={definition.id}
              definition={definition}
              stat={
                definition.statKey ? modules?.[definition.statKey] : undefined
              }
              intelStat={intelStat}
              loading={loading}
              failed={failed}
            />
          ))}
        </Grid>
      ) : (
        <Grid
          templateColumns={{
            base: "minmax(0, 1fr)",
            sm: "repeat(2, minmax(0, 1fr))",
            md: "repeat(3, minmax(0, 1fr))",
            "2xl": "repeat(6, minmax(0, 1fr))",
          }}
          gap={3}
        >
          {MODULE_DEFINITIONS.map((definition) => {
            if (definition.id === "tender_intelligence") {
              return (
                <IntelPipelineCard
                  key={definition.id}
                  definition={definition}
                  intelStat={intelStat}
                  loading={loading}
                  failed={failed}
                />
              );
            }
            if (definition.id === "material") {
              return (
                <MaterialPipelineCard
                  key={definition.id}
                  definition={definition}
                  stat={modules?.material}
                  loading={loading}
                  failed={failed}
                />
              );
            }
            return (
              <WorkflowPipelineCard
                key={definition.id}
                definition={definition}
                stat={
                  definition.statKey ? modules?.[definition.statKey] : undefined
                }
                period={period}
                loading={loading}
                failed={failed}
              />
            );
          })}
        </Grid>
      )}
    </Box>
  );
}
