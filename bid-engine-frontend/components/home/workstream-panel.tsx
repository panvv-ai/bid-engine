"use client";

/* Hallmark · component: workstream-panel · genre: modern-minimal · theme: deep-sea-workbench (preserved tokens)
 * 合并原“继续工作”与“待关注”为单一近期工作推进清单：
 * 未完成/执行中/失败/待确认置顶，其余按更新时间倒序；支持状态与模块轻量筛选。
 */
import type { ReactNode } from "react";
import NextLink from "next/link";
import {
  Badge,
  Box,
  Button,
  Flex,
  Heading,
  HStack,
  Icon,
  IconButton,
  Link,
  Progress,
  Skeleton,
  Stack,
  Text,
  Tooltip,
  VStack,
} from "@chakra-ui/react";
import {
  FiCheckCircle,
  FiChevronRight,
  FiClock,
  FiEdit3,
  FiFileText,
  FiMessageSquare,
  FiRefreshCw,
  FiShield,
} from "react-icons/fi";
import { useReducedMotion } from "framer-motion";

import type {
  HomeWorkCounts,
  HomeWorkItem,
  HomeWorkModuleFilter,
  HomeWorkStatusFilter,
} from "@/service/home";
import { HOME_MODULE_LABELS } from "@/app/(main)/home-modules.mjs";
import SegmentedPills from "./segmented-pills";

const MODULE_LABELS = HOME_MODULE_LABELS as Record<string, string>;

const STATUS_TABS: Array<{ key: HomeWorkStatusFilter; label: string }> = [
  { key: "all", label: "全部" },
  { key: "active", label: "进行中与待处理" },
  { key: "completed", label: "已完成" },
];

const MODULE_FILTERS: Array<{ key: HomeWorkModuleFilter; label: string }> = [
  { key: "all", label: "全部模块" },
  { key: "bid_ask", label: "评标 / 问标" },
  { key: "bid_analysis", label: "招标解析" },
  { key: "bid_generation", label: "标书生成" },
  { key: "bid_review", label: "标书审核" },
];

const SCOPE_LABELS: Record<string, string> = {
  intel: "情报评标",
  analysis: "解析问标",
  global: "全局评标",
};

const FOCUS_RING = {
  outline: "none",
  boxShadow: "0 0 0 2px var(--chakra-colors-gold-500)",
};

function getWorkHref(item: HomeWorkItem) {
  if (item.module === "bid_ask") {
    return item.session_id
      ? `/bid-ask?session=${encodeURIComponent(item.session_id)}`
      : "/bid-ask";
  }
  if (item.module === "bid_analysis") {
    if (
      item.status === "succeeded" ||
      item.status === "succeeded_with_warnings"
    ) {
      return `/bid-analysis/${item.id}`;
    }
    return "/bid-analysis";
  }
  if (item.module === "bid_generation") return `/file-gen/${item.id}`;
  if (item.module === "bid_review") return `/bid-audit/${item.id}`;
  return "/";
}

function getModuleVisual(moduleKey: string) {
  switch (moduleKey) {
    case "bid_ask":
      return { icon: FiMessageSquare, bg: "gold.50", color: "gold.700" };
    case "bid_generation":
      return { icon: FiEdit3, bg: "primary.50", color: "primary.600" };
    case "bid_review":
      return { icon: FiShield, bg: "success.50", color: "success.700" };
    default:
      return { icon: FiFileText, bg: "primary.50", color: "primary.700" };
  }
}

function getStatusBadge(item: HomeWorkItem): {
  label: string;
  bg: string;
  color: string;
  accentBar?: string;
} {
  if (item.module === "bid_ask") {
    return {
      label: SCOPE_LABELS[item.scope_type || "global"] || "评标会话",
      bg: "gold.50",
      color: "gold.800",
    };
  }
  switch (item.status) {
    case "failed":
      return {
        label: "执行失败",
        bg: "error.50",
        color: "error.700",
        accentBar: "error.500",
      };
    case "paused":
      return {
        label: "已暂停",
        bg: "warning.50",
        color: "warning.800",
        accentBar: "warning.500",
      };
    case "outline_review":
      return {
        label: "待确认大纲",
        bg: "warning.50",
        color: "warning.800",
        accentBar: "warning.500",
      };
    case "running":
      return {
        label: "执行中",
        bg: "primary.50",
        color: "primary.700",
        accentBar: "primary.500",
      };
    case "parsing":
      return {
        label: "解析中",
        bg: "primary.50",
        color: "primary.700",
        accentBar: "primary.500",
      };
    case "generating":
      return {
        label: "生成中",
        bg: "primary.50",
        color: "primary.700",
        accentBar: "primary.500",
      };
    case "succeeded_with_warnings":
      return {
        label: "已完成 · 有告警",
        bg: "warning.50",
        color: "warning.800",
      };
    case "succeed":
      if (
        (item.error_count ?? 0) > 0 ||
        (item.todo_count ?? 0) > 0 ||
        (item.warning_count ?? 0) > 0
      ) {
        return {
          label: "待整改风险",
          bg: "error.50",
          color: "error.700",
        };
      }
      return { label: "审核通过", bg: "success.50", color: "success.700" };
    case "succeeded":
      return { label: "已完成", bg: "success.50", color: "success.700" };
    case "draft":
      return { label: "草稿", bg: "neutral.100", color: "neutral.700" };
    case "cancelled":
      return { label: "已取消", bg: "neutral.100", color: "neutral.600" };
    default:
      return {
        label: item.status || "状态未知",
        bg: "neutral.100",
        color: "neutral.700",
      };
  }
}

function formatRelativeTime(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "时间未知";
  const now = new Date();
  const diffMs = now.getTime() - date.getTime();
  const diffMin = Math.floor(diffMs / 60000);
  if (diffMin >= 0 && diffMin < 1) return "刚刚";
  if (diffMin >= 1 && diffMin < 60) return `${diffMin} 分钟前`;

  const pad = (n: number) => String(n).padStart(2, "0");
  const hm = `${pad(date.getHours())}:${pad(date.getMinutes())}`;
  const isSameDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate();
  if (isSameDay) return `今日 ${hm}`;

  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  const isYesterday =
    date.getFullYear() === yesterday.getFullYear() &&
    date.getMonth() === yesterday.getMonth() &&
    date.getDate() === yesterday.getDate();
  if (isYesterday) return `昨天 ${hm}`;

  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${hm}`;
}

function buildDetailMeta(item: HomeWorkItem) {
  const parts: string[] = [MODULE_LABELS[item.module] || item.module];
  if ((item.error_count ?? 0) > 0) parts.push(`高风险 ${item.error_count}`);
  if ((item.todo_count ?? 0) > 0) parts.push(`待整改 ${item.todo_count}`);
  if ((item.warning_count ?? 0) > 0) parts.push(`告警 ${item.warning_count}`);
  return parts.join(" · ");
}

function WorkstreamRow({ item }: { item: HomeWorkItem }) {
  const reducedMotion = useReducedMotion();
  const visual = getModuleVisual(item.module);
  const badge = getStatusBadge(item);
  const isRunning =
    item.status === "running" ||
    item.status === "parsing" ||
    item.status === "generating";
  const showProgress = isRunning && item.progress > 0 && item.progress < 100;

  return (
    <Link
      as={NextLink}
      href={getWorkHref(item)}
      position="relative"
      display="grid"
      gridTemplateColumns={{
        base: "36px minmax(0, 1fr)",
        sm: "36px minmax(0, 1fr) auto",
      }}
      alignItems="center"
      gap={3}
      px={3.5}
      py={3}
      borderRadius="12px"
      border="1px solid"
      borderColor={item.is_active ? "primary.100" : "transparent"}
      bg={item.is_active ? "neutral.50" : "transparent"}
      textDecoration="none"
      overflow="hidden"
      transition={
        reducedMotion
          ? "none"
          : "background-color 0.14s ease, border-color 0.14s ease"
      }
      _hover={{
        textDecoration: "none",
        bg: "workbench.canvas",
        borderColor: "workbench.line",
        "& .row-chevron": {
          color: "primary.600",
          transform: reducedMotion ? undefined : "translateX(2px)",
        },
      }}
      _active={{ transform: reducedMotion ? undefined : "translateY(1px)" }}
      _focusVisible={FOCUS_RING}
    >
      {/* 置顶状态左侧 3px 识别条 */}
      {badge.accentBar ? (
        <Box
          aria-hidden
          position="absolute"
          left={0}
          top="6px"
          bottom="6px"
          w="3px"
          borderRadius="full"
          bg={badge.accentBar}
        />
      ) : null}

      <Flex
        w="36px"
        h="36px"
        align="center"
        justify="center"
        borderRadius="10px"
        bg={visual.bg}
        color={visual.color}
        flexShrink={0}
        aria-hidden
      >
        <Icon as={visual.icon} boxSize={4} />
      </Flex>

      <Box minW={0}>
        <HStack spacing={2} align="center">
          <Text
            fontSize="sm"
            fontWeight="650"
            color="workbench.text"
            noOfLines={1}
          >
            {item.name}
          </Text>
          {item.is_active ? (
            <Badge
              flexShrink={0}
              fontSize="10px"
              px={1.5}
              py={0}
              borderRadius="md"
              bg="primary.600"
              color="white"
              lineHeight="1.6"
            >
              置顶
            </Badge>
          ) : null}
        </HStack>

        <Text
          mt={0.5}
          fontSize="xs"
          color="workbench.muted"
          noOfLines={1}
          sx={{ fontVariantNumeric: "tabular-nums" }}
        >
          {buildDetailMeta(item)} · {formatRelativeTime(item.updated_at)}
        </Text>

        {showProgress ? (
          <HStack mt={2} spacing={2.5} maxW="260px">
            <Progress
              value={item.progress}
              size="xs"
              flex="1"
              borderRadius="full"
              colorScheme="primary"
              bg="neutral.200"
            />
            <Text
              fontFamily="mono"
              fontSize="11px"
              fontWeight="600"
              color="primary.700"
              sx={{ fontVariantNumeric: "tabular-nums" }}
            >
              {item.progress}%
            </Text>
          </HStack>
        ) : null}
      </Box>

      <HStack
        gridColumn={{ base: 2, sm: 3 }}
        justifySelf={{ base: "start", sm: "end" }}
        spacing={2}
        flexShrink={0}
      >
        <Badge
          px={2.5}
          py={1}
          borderRadius="full"
          fontSize="11px"
          fontWeight="600"
          bg={badge.bg}
          color={badge.color}
          whiteSpace="nowrap"
        >
          {badge.label}
        </Badge>
        <Icon
          as={FiChevronRight}
          className="row-chevron"
          boxSize={4}
          color="neutral.400"
          display={{ base: "none", sm: "block" }}
          transition={
            reducedMotion ? "none" : "transform 0.14s ease, color 0.14s ease"
          }
        />
      </HStack>
    </Link>
  );
}

export interface WorkstreamPanelProps {
  items: HomeWorkItem[];
  counts: HomeWorkCounts;
  statusFilter: HomeWorkStatusFilter;
  moduleFilter: HomeWorkModuleFilter;
  // eslint-disable-next-line no-unused-vars
  onStatusChange: (next: HomeWorkStatusFilter) => void;
  // eslint-disable-next-line no-unused-vars
  onModuleChange: (next: HomeWorkModuleFilter) => void;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
}

export default function WorkstreamPanel({
  items,
  counts,
  statusFilter,
  moduleFilter,
  onStatusChange,
  onModuleChange,
  loading,
  error,
  onRetry,
}: WorkstreamPanelProps) {
  const reducedMotion = useReducedMotion();

  const tabCount = (key: HomeWorkStatusFilter) => {
    if (key === "active") return counts.active;
    if (key === "completed") return counts.completed;
    return counts.all;
  };

  const statusOptions = STATUS_TABS.map((tab) => ({
    key: tab.key,
    label: tab.label,
    count: tabCount(tab.key),
    highlightCount: tab.key === "active",
  }));

  let listContent: ReactNode;
  if (loading) {
    listContent = (
      <Stack spacing={2}>
        {[0, 1, 2, 3, 4].map((idx) => (
          <Skeleton key={idx} h="66px" borderRadius="12px" />
        ))}
      </Stack>
    );
  } else if (error) {
    listContent = (
      <Flex
        minH="220px"
        align="center"
        justify="center"
        direction="column"
        gap={3}
        color="workbench.muted"
      >
        <Text fontSize="sm">近期工作加载失败，请稍后重试。</Text>
        <Button
          size="sm"
          minH="38px"
          variant="outline"
          leftIcon={<FiRefreshCw />}
          onClick={onRetry}
        >
          重新加载
        </Button>
      </Flex>
    );
  } else if (items.length === 0) {
    listContent = (
      <Flex
        minH="220px"
        align="center"
        justify="center"
        direction="column"
        textAlign="center"
        px={4}
      >
        <Icon
          as={statusFilter === "active" ? FiCheckCircle : FiClock}
          boxSize={7}
          color={statusFilter === "active" ? "success.500" : "neutral.400"}
        />
        <Text mt={3} fontSize="sm" fontWeight="700" color="workbench.text">
          {statusFilter === "active"
            ? "当前没有进行中或阻塞任务"
            : "暂无符合条件的近期工作"}
        </Text>
        <Text mt={1} fontSize="xs" color="workbench.muted" maxW="36ch">
          {statusFilter === "active"
            ? "所有解析、写标与审核任务已处于平稳状态，可切换查看全部记录。"
            : "从上方业务链路发起解析、写标、审核或评标问询后，进展会按时间汇集于此。"}
        </Text>
        {(statusFilter !== "all" || moduleFilter !== "all") && (
          <Button
            mt={3.5}
            size="xs"
            minH="32px"
            variant="outline"
            onClick={() => {
              onStatusChange("all");
              onModuleChange("all");
            }}
          >
            查看全部近期工作
          </Button>
        )}
      </Flex>
    );
  } else {
    listContent = (
      <VStack spacing={1.5} align="stretch">
        {items.map((item) => (
          <WorkstreamRow
            key={`${item.module}-${item.session_id || item.id}`}
            item={item}
          />
        ))}
      </VStack>
    );
  }

  return (
    <Box
      id="home-workstream"
      minW={0}
      p={{ base: 4, md: 5 }}
      borderRadius="16px"
      bg="workbench.paper"
      border="1px solid"
      borderColor="workbench.line"
      display="flex"
      flexDirection="column"
    >
      {/* 标题与状态切换 */}
      <Flex
        align={{ base: "flex-start", md: "center" }}
        justify="space-between"
        direction={{ base: "column", md: "row" }}
        gap={3}
      >
        <Box minW={0}>
          <HStack spacing={2}>
            <Icon as={FiClock} color="primary.600" boxSize={4} />
            <Heading
              as="h2"
              fontSize="md"
              fontWeight="750"
              color="workbench.text"
            >
              近期工作
            </Heading>
            <Tooltip label="刷新列表" placement="top" hasArrow>
              <IconButton
                aria-label="刷新近期工作"
                icon={<FiRefreshCw />}
                size="xs"
                variant="ghost"
                color="workbench.muted"
                isLoading={loading}
                onClick={onRetry}
                _focusVisible={FOCUS_RING}
              />
            </Tooltip>
          </HStack>
          <Text mt={0.5} fontSize="xs" color="workbench.muted">
            未完成、执行中与失败项自动置顶，其余按更新时间倒序
          </Text>
        </Box>

        <SegmentedPills
          options={statusOptions}
          value={statusFilter}
          onChange={onStatusChange}
          ariaLabel="工作状态筛选"
        />
      </Flex>

      {/* 模块胶囊快捷筛选（清爽无硬框线） */}
      <Flex
        mt={3}
        pb={3}
        gap={1.5}
        wrap="wrap"
        borderBottom="1px solid"
        borderColor="workbench.line"
      >
        {MODULE_FILTERS.map((mod) => {
          const active = moduleFilter === mod.key;
          return (
            <Box
              key={mod.key}
              as="button"
              type="button"
              minH="28px"
              px={3}
              borderRadius="full"
              border="none"
              bg={active ? "primary.600" : "workbench.canvas"}
              color={active ? "white" : "workbench.muted"}
              fontSize="xs"
              fontWeight={active ? "650" : "500"}
              whiteSpace="nowrap"
              cursor="pointer"
              aria-pressed={active}
              onClick={() => onModuleChange(mod.key)}
              transition={
                reducedMotion
                  ? "none"
                  : "background-color 0.14s ease, color 0.14s ease"
              }
              _hover={{
                bg: active ? "primary.700" : "neutral.200",
                color: active ? "white" : "workbench.text",
              }}
              _active={{ transform: reducedMotion ? undefined : "scale(0.98)" }}
              _focusVisible={FOCUS_RING}
            >
              {mod.label}
            </Box>
          );
        })}
      </Flex>

      {/* 列表主体 */}
      <Box mt={3} flex="1">
        {listContent}
      </Box>
    </Box>
  );
}
