"use client";

/* Hallmark · component: insight-trace-panel (bid-analysis-v3) · genre: modern-minimal · theme: BidEngine deep-sea/gold
 * states: default · hover · focus-visible · active · running · empty · done · warning
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V5
 */

import React, { useState } from "react";
import {
  Badge,
  Box,
  Collapse,
  Flex,
  Icon,
  Spinner,
  Text,
} from "@chakra-ui/react";
import {
  FiCheckCircle,
  FiChevronDown,
  FiChevronUp,
  FiCpu,
  FiLayers,
  FiSearch,
  FiShield,
  FiSliders,
} from "react-icons/fi";
import type { AnalysisAgentTraceItem } from "@/service/bid-analysis";

const INSIGHT_NODE_META: Record<
  string,
  { label: string; icon: React.ElementType; color: string; bg: string }
> = {
  rule_checks: {
    label: "规则预检",
    icon: FiSliders,
    color: "teal.700",
    bg: "teal.50",
  },
  curate_risks: {
    label: "风险整编",
    icon: FiCpu,
    color: "primary.700",
    bg: "primary.50",
  },
  verify_item: {
    label: "全文检索核实",
    icon: FiSearch,
    color: "info.700",
    bg: "info.50",
  },
  prioritize: {
    label: "去重排序",
    icon: FiLayers,
    color: "gold.700",
    bg: "gold.50",
  },
  critic: {
    label: "质检把关",
    icon: FiShield,
    color: "success.700",
    bg: "success.50",
  },
};

function statusMeta(status: string, running: boolean) {
  const eff = !running && status === "running" ? "done" : status;
  if (eff === "running") {
    return { label: "执行中", bg: "primary.50", color: "primary.700" };
  }
  if (eff === "warning") {
    return { label: "触发修订", bg: "warning.50", color: "warning.700" };
  }
  if (eff === "error") {
    return { label: "异常", bg: "error.50", color: "error.700" };
  }
  return { label: "已完成", bg: "success.50", color: "success.700" };
}

export function InsightTracePanel({
  traces,
  running = false,
}: {
  traces: AnalysisAgentTraceItem[];
  running?: boolean;
}) {
  const [expanded, setExpanded] = useState<boolean>(running);
  if (!running && traces.length === 0) return null;

  const latest = traces[traces.length - 1];

  return (
    <Box
      bg="workbench.paper"
      border="1px solid"
      borderColor={running ? "primary.200" : "workbench.line"}
      borderRadius="12px"
      overflow="hidden"
    >
      <Flex
        as="button"
        type="button"
        w="full"
        px={4}
        py={2.5}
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
          {running ? <Spinner size="xs" color="gold.400" /> : <FiCpu size={13} />}
        </Flex>
        <Text fontSize="12px" fontWeight={700} color="workbench.text" flexShrink={0}>
          AI 深度洞察执行轨迹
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
          {running ? `执行中 · ${traces.length} 步` : `共 ${traces.length} 步`}
        </Badge>
        {latest && (
          <Text
            fontSize="11px"
            color="neutral.500"
            noOfLines={1}
            minW={0}
            flex={1}
            display={{ base: "none", sm: "block" }}
          >
            {latest.title}
          </Text>
        )}
        <Flex align="center" gap={1} color="neutral.500" flexShrink={0} ml="auto">
          <Text fontSize="11px" fontWeight={500}>
            {expanded ? "收起" : "展开回放"}
          </Text>
          <Icon as={expanded ? FiChevronUp : FiChevronDown} boxSize={3.5} />
        </Flex>
      </Flex>

      <Collapse in={expanded} animateOpacity>
        <Box
          borderTop="1px solid"
          borderColor="neutral.100"
          px={4}
          py={3}
          bg="white"
          maxH="260px"
          overflowY="auto"
          className="thin-scrollbars"
        >
          {traces.length === 0 ? (
            <Text fontSize="12px" color="neutral.400" textAlign="center" py={2}>
              正在启动深度洞察编排…
            </Text>
          ) : (
            <Flex direction="column" gap={1.5}>
              {traces.map((tr) => {
                const meta = INSIGHT_NODE_META[tr.node] || {
                  label: tr.node || "洞察步骤",
                  icon: FiCheckCircle,
                  color: "primary.700",
                  bg: "primary.50",
                };
                const st = statusMeta(tr.status, running);
                const pages = Array.isArray(tr.detail?.pages)
                  ? (tr.detail?.pages as number[]).filter((p) => Number(p) > 0)
                  : [];
                return (
                  <Flex
                    key={`${tr.id}-${tr.step_key}`}
                    align="flex-start"
                    gap={2}
                    px={2.5}
                    py={2}
                    borderRadius="10px"
                    bg="neutral.50"
                    border="1px solid"
                    borderColor="neutral.100"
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
                      <Icon as={meta.icon} boxSize={3} />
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
                        <Text fontSize="12px" color="neutral.700" lineHeight="1.45">
                          {tr.title}
                        </Text>
                      </Flex>
                      {pages.length > 0 && (
                        <Flex mt={1} gap={1} flexWrap="wrap">
                          {pages.map((p) => (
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
                        </Flex>
                      )}
                    </Box>
                    <Badge
                      variant="subtle"
                      bg={st.bg}
                      color={st.color}
                      fontSize="9px"
                      borderRadius="full"
                      px={1.5}
                      flexShrink={0}
                    >
                      {st.label}
                    </Badge>
                  </Flex>
                );
              })}
            </Flex>
          )}
        </Box>
      </Collapse>
    </Box>
  );
}
