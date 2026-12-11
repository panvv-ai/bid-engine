"use client";

/* eslint-disable no-unused-vars */

/* Hallmark · component: insight-sections · genre: modern-minimal · theme: BidEngine deep-sea/gold (design.md, locked)
 * states: default · hover · focus · active · disabled · loading · error · success
 * Hallmark · pre-emit critique: P5 H5 E4 S5 R5 V4
 */

import {
  Accordion,
  AccordionButton,
  AccordionIcon,
  AccordionItem,
  AccordionPanel,
  Badge,
  Box,
  Button,
  Flex,
  HStack,
  Icon,
  Text,
  VStack,
  useToast,
} from "@chakra-ui/react";
import type { ReactNode } from "react";
import {
  FiAlertTriangle,
  FiBookOpen,
  FiCheck,
  FiCopy,
  FiHelpCircle,
  FiMapPin,
} from "react-icons/fi";

import { DataSurface } from "@/components/analysis/bid-analysis-v3/workspace";

import { buildClarifyDraft } from "./model.mjs";
import type {
  SummaryEvidence,
  SummaryInsightMeta,
  SummaryRiskItem,
} from "./types";

type ResolveFn = (
  index: number,
  resolved: boolean,
  kind?: string,
  key?: string,
) => void;

type SharedProps = {
  onResolveRisk?: ResolveFn;
  resolvingRiskIndex?: number | null;
  onJumpClause?: (clauseId: number) => void;
  onOpenEvidence?: (label: string, evidence: SummaryEvidence[]) => void;
};

const FOCUS_RING = { boxShadow: "0 0 0 3px var(--chakra-colors-gold-300)" };

async function copyText(text: string) {
  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  throw new Error("clipboard unavailable");
}

function EvidenceLinks({
  item,
  onJumpClause,
  onOpenEvidence,
}: {
  item: SummaryRiskItem;
} & Pick<SharedProps, "onJumpClause" | "onOpenEvidence">) {
  const pages = Array.from(
    new Set((item.evidence || []).map((ev) => ev.page_no).filter((p) => p > 0)),
  ).slice(0, 3);
  const clauseId = item.clause_ids?.[0];
  if (!pages.length && !clauseId) {
    return item.kind === "confirm" ? (
      <Text fontSize="xs" color="workbench.muted">
        原文未提及相关内容
      </Text>
    ) : null;
  }
  return (
    <HStack spacing={1.5} wrap="wrap">
      {pages.map((page) => (
        <Button
          key={page}
          size="xs"
          minH="32px"
          variant="outline"
          colorScheme="primary"
          leftIcon={<FiMapPin />}
          fontFamily="mono"
          _focusVisible={FOCUS_RING}
          isDisabled={!onOpenEvidence}
          onClick={() =>
            onOpenEvidence?.(
              item.title || item.text,
              (item.evidence || []).filter((ev) => ev.page_no === page),
            )
          }
        >
          P{page}
        </Button>
      ))}
      {clauseId && onJumpClause && (
        <Button
          size="xs"
          minH="32px"
          variant="ghost"
          colorScheme="primary"
          leftIcon={<FiBookOpen />}
          _focusVisible={FOCUS_RING}
          onClick={() => onJumpClause(clauseId)}
        >
          查看条款
        </Button>
      )}
    </HStack>
  );
}

function RiskRow({
  item,
  rank,
  muted = false,
  onResolveRisk,
  resolvingRiskIndex,
  onJumpClause,
  onOpenEvidence,
}: {
  item: SummaryRiskItem;
  rank?: number;
  muted?: boolean;
} & SharedProps) {
  return (
    <Flex
      gap={3}
      py={3.5}
      align="flex-start"
      borderTop="1px solid"
      borderColor="workbench.line"
      _first={{ borderTop: "none", pt: 1 }}
    >
      {rank !== undefined && (
        <Text
          w="28px"
          flexShrink={0}
          pt={0.5}
          fontFamily="mono"
          fontSize="sm"
          fontWeight="760"
          color={muted ? "workbench.muted" : "error.600"}
        >
          {String(rank).padStart(2, "0")}
        </Text>
      )}
      <Box flex={1} minW={0}>
        <HStack spacing={2} wrap="wrap">
          <Text fontWeight="720" color="workbench.text">
            {item.title || item.text}
          </Text>
          {item.label && (
            <Badge colorScheme={muted ? "gray" : "red"} variant="subtle">
              {item.label}
            </Badge>
          )}
        </HStack>
        {item.title && item.text && item.text !== item.title && (
          <Text mt={1} fontSize="sm" lineHeight="1.75" color="workbench.muted">
            {item.text}
          </Text>
        )}
        {(item.impact || item.action) && (
          <VStack mt={2} align="stretch" spacing={1}>
            {item.impact && (
              <Text fontSize="sm" lineHeight="1.7">
                <Text as="span" fontWeight="700" color="error.700" mr={1.5}>
                  影响
                </Text>
                {item.impact}
              </Text>
            )}
            {item.action && (
              <Text fontSize="sm" lineHeight="1.7">
                <Text as="span" fontWeight="700" color="primary.700" mr={1.5}>
                  建议
                </Text>
                {item.action}
              </Text>
            )}
          </VStack>
        )}
        <Box mt={2.5}>
          <EvidenceLinks
            item={item}
            onJumpClause={onJumpClause}
            onOpenEvidence={onOpenEvidence}
          />
        </Box>
      </Box>
      <Button
        size="sm"
        minH="44px"
        flexShrink={0}
        variant="outline"
        colorScheme="primary"
        _focusVisible={FOCUS_RING}
        isLoading={resolvingRiskIndex === item.index}
        loadingText="保存中"
        onClick={() => onResolveRisk?.(item.index, true, item.kind, item.key)}
      >
        已知悉
      </Button>
    </Flex>
  );
}

function ResolvedList({
  items,
  label,
  onResolveRisk,
  resolvingRiskIndex,
}: {
  items: SummaryRiskItem[];
  label: string;
} & Pick<SharedProps, "onResolveRisk" | "resolvingRiskIndex">) {
  if (!items.length) return null;
  return (
    <Accordion mt={3} allowToggle reduceMotion>
      <AccordionItem
        border="1px solid"
        borderColor="workbench.line"
        borderRadius="12px"
        overflow="hidden"
      >
        <AccordionButton
          minH="44px"
          px={3.5}
          py={2.5}
          _focusVisible={FOCUS_RING}
        >
          <Text flex={1} textAlign="left" fontSize="sm" fontWeight="680">
            {label} {items.length} 项
          </Text>
          <AccordionIcon color="workbench.muted" />
        </AccordionButton>
        <AccordionPanel px={3.5} py={3}>
          <VStack align="stretch" spacing={2}>
            {items.map((item) => (
              <Flex key={item.key || item.index} align="flex-start" gap={3}>
                <Icon as={FiCheck} mt={1} color="success.600" flexShrink={0} />
                <Text
                  flex={1}
                  minW={0}
                  fontSize="sm"
                  lineHeight="1.75"
                  color="workbench.muted"
                >
                  {item.title || item.text}
                </Text>
                <Button
                  size="sm"
                  minH="40px"
                  flexShrink={0}
                  variant="ghost"
                  _focusVisible={FOCUS_RING}
                  isLoading={resolvingRiskIndex === item.index}
                  loadingText="处理中"
                  onClick={() =>
                    onResolveRisk?.(item.index, false, item.kind, item.key)
                  }
                >
                  撤销
                </Button>
              </Flex>
            ))}
          </VStack>
        </AccordionPanel>
      </AccordionItem>
    </Accordion>
  );
}

function SectionHead({
  icon,
  tone,
  title,
  hint,
  badge,
  action,
}: {
  icon: typeof FiAlertTriangle;
  tone: "error" | "primary";
  title: string;
  hint: string;
  badge?: string;
  action?: ReactNode;
}) {
  return (
    <Flex align="center" justify="space-between" gap={3} wrap="wrap">
      <Flex align="center" gap={2.5} minW={0}>
        <Flex
          w="36px"
          h="36px"
          flexShrink={0}
          borderRadius="10px"
          align="center"
          justify="center"
          bg={`${tone}.50`}
          color={`${tone}.600`}
          border="1px solid"
          borderColor={`${tone}.100`}
        >
          <Icon as={icon} boxSize={4} />
        </Flex>
        <Box minW={0}>
          <HStack spacing={2}>
            <Text fontWeight="740">{title}</Text>
            {badge && (
              <Badge
                colorScheme={tone === "error" ? "red" : "blue"}
                variant="subtle"
              >
                {badge}
              </Badge>
            )}
          </HStack>
          <Text mt={0.5} fontSize="xs" color="workbench.muted">
            {hint}
          </Text>
        </Box>
      </Flex>
      {action}
    </Flex>
  );
}

export function InsightRiskSections({
  must,
  watch,
  confirms,
  insight,
  ...shared
}: {
  must: SummaryRiskItem[];
  watch: SummaryRiskItem[];
  confirms: SummaryRiskItem[];
  insight?: SummaryInsightMeta;
} & SharedProps) {
  const toast = useToast();
  const openMust = must.filter((item) => !item.resolved);
  const openWatch = watch.filter((item) => !item.resolved);
  const resolvedRisks = [...must, ...watch].filter((item) => item.resolved);
  const openConfirms = confirms.filter((item) => !item.resolved);
  const resolvedConfirms = confirms.filter((item) => item.resolved);
  const fallback = insight?.mode === "fallback";
  const clarifyDraft = buildClarifyDraft(confirms);

  const copy = async (text: string, success: string) => {
    try {
      await copyText(text);
      toast({ status: "success", title: success, duration: 2000 });
    } catch {
      toast({ status: "error", title: "复制失败，请手动选择文本复制" });
    }
  };

  return (
    <>
      <DataSurface p={5} boxShadow="none">
        <SectionHead
          icon={FiAlertTriangle}
          tone="error"
          title="必看风险"
          badge={openMust.length ? `${openMust.length} 项` : undefined}
          hint={
            fallback
              ? "整编未完成，以下为摘要草稿，请结合原文核验"
              : "影响能否投标、是否废标与报价成本的事项，已关联原文"
          }
        />
        {openMust.length > 0 ? (
          <Box mt={3}>
            {openMust.map((item, index) => (
              <RiskRow
                key={item.key}
                item={item}
                rank={index + 1}
                {...shared}
              />
            ))}
          </Box>
        ) : (
          <Text mt={4} fontSize="sm" color="workbench.muted" lineHeight="1.75">
            {must.length
              ? "必看风险均已知悉。"
              : "未识别到必看风险，建议仍结合条款页核对否决与资格要求。"}
          </Text>
        )}
        {openWatch.length > 0 && (
          <Accordion mt={3} allowToggle reduceMotion>
            <AccordionItem
              border="1px solid"
              borderColor="workbench.line"
              borderRadius="12px"
              overflow="hidden"
            >
              <AccordionButton
                minH="44px"
                px={3.5}
                py={2.5}
                _focusVisible={FOCUS_RING}
              >
                <Text flex={1} textAlign="left" fontSize="sm" fontWeight="680">
                  其余关注 {openWatch.length} 项
                </Text>
                <AccordionIcon color="workbench.muted" />
              </AccordionButton>
              <AccordionPanel px={3.5} py={1}>
                {openWatch.map((item) => (
                  <RiskRow key={item.key} item={item} muted {...shared} />
                ))}
              </AccordionPanel>
            </AccordionItem>
          </Accordion>
        )}
        <ResolvedList
          items={resolvedRisks}
          label="已知悉"
          onResolveRisk={shared.onResolveRisk}
          resolvingRiskIndex={shared.resolvingRiskIndex}
        />
      </DataSurface>

      <DataSurface p={5} boxShadow="none">
        <SectionHead
          icon={FiHelpCircle}
          tone="primary"
          title="待确认事项"
          badge={openConfirms.length ? `${openConfirms.length} 项` : undefined}
          hint="已在全文中核对仍未写明、表述含糊或前后矛盾的事项，可直接用于澄清"
          action={
            clarifyDraft ? (
              <Button
                size="sm"
                minH="44px"
                variant="outline"
                colorScheme="primary"
                leftIcon={<FiCopy />}
                _focusVisible={FOCUS_RING}
                onClick={() => copy(clarifyDraft, "澄清问题已复制")}
              >
                复制全部澄清问题
              </Button>
            ) : undefined
          }
        />
        {openConfirms.length > 0 ? (
          <VStack mt={4} align="stretch" spacing={3}>
            {openConfirms.map((item) => (
              <Box
                key={item.key}
                p={4}
                borderRadius="12px"
                border="1px solid"
                borderColor="workbench.line"
                bg="white"
              >
                <Flex gap={3} align="flex-start">
                  <Box flex={1} minW={0}>
                    <HStack spacing={2} wrap="wrap">
                      <Text fontWeight="720">{item.title || item.text}</Text>
                      {item.label && (
                        <Badge colorScheme="blue" variant="subtle">
                          {item.label}
                        </Badge>
                      )}
                    </HStack>
                    {item.title && item.text && item.text !== item.title && (
                      <Text
                        mt={1}
                        fontSize="sm"
                        lineHeight="1.75"
                        color="workbench.muted"
                      >
                        {item.text}
                      </Text>
                    )}
                  </Box>
                  <Button
                    size="sm"
                    minH="44px"
                    flexShrink={0}
                    variant="outline"
                    colorScheme="primary"
                    _focusVisible={FOCUS_RING}
                    isLoading={shared.resolvingRiskIndex === item.index}
                    loadingText="保存中"
                    onClick={() =>
                      shared.onResolveRisk?.(
                        item.index,
                        true,
                        item.kind,
                        item.key,
                      )
                    }
                  >
                    已澄清
                  </Button>
                </Flex>
                {item.clarify_question && (
                  <Flex
                    mt={3}
                    gap={2}
                    align="flex-start"
                    p={3}
                    borderRadius="10px"
                    bg="primary.50"
                    borderLeft="3px solid"
                    borderLeftColor="gold.400"
                  >
                    <Box flex={1} minW={0}>
                      <Text fontSize="xs" fontWeight="700" color="primary.700">
                        建议澄清问题
                      </Text>
                      <Text
                        mt={1}
                        fontSize="sm"
                        lineHeight="1.75"
                        color="workbench.text"
                      >
                        {item.clarify_question}
                      </Text>
                    </Box>
                    <Button
                      size="sm"
                      minH="40px"
                      flexShrink={0}
                      variant="ghost"
                      colorScheme="primary"
                      leftIcon={<FiCopy />}
                      _focusVisible={FOCUS_RING}
                      onClick={() =>
                        copy(item.clarify_question || "", "已复制")
                      }
                    >
                      复制
                    </Button>
                  </Flex>
                )}
                <Box mt={2.5}>
                  <EvidenceLinks
                    item={item}
                    onJumpClause={shared.onJumpClause}
                    onOpenEvidence={shared.onOpenEvidence}
                  />
                </Box>
              </Box>
            ))}
          </VStack>
        ) : (
          <Text mt={4} fontSize="sm" color="workbench.muted" lineHeight="1.75">
            {confirms.length
              ? "待确认事项均已澄清。"
              : "全文核对后未发现需要澄清的事项。"}
          </Text>
        )}
        <ResolvedList
          items={resolvedConfirms}
          label="已澄清"
          onResolveRisk={shared.onResolveRisk}
          resolvingRiskIndex={shared.resolvingRiskIndex}
        />
      </DataSurface>
    </>
  );
}
