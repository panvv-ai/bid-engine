"use client";

/* Hallmark · component: clue-modal (bid-audit HITL & recheck) · genre: modern-minimal · theme: BidEngine deep-sea/gold
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V4
 */

import React, { useEffect, useMemo, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Flex,
  FormControl,
  FormHelperText,
  FormLabel,
  Input,
  Modal,
  ModalBody,
  ModalCloseButton,
  ModalContent,
  ModalFooter,
  ModalHeader,
  ModalOverlay,
  Select,
  Text,
  Textarea,
  useToast,
} from "@chakra-ui/react";
import { FiAlertCircle, FiCheckCircle, FiRefreshCw } from "react-icons/fi";
import {
  ChecklistItem,
  RecheckOptions,
  ResumeItemPayload,
  findingMeta,
} from "./types";

export type ClueModalMode = "resume" | "recheck";

interface Props {
  isOpen: boolean;
  mode: ClueModalMode;
  item: ChecklistItem | null;
  onClose: () => void;
  onSubmitRecheck: (itemId: number, opts: RecheckOptions) => Promise<void>;
  onSubmitResume: (payload: ResumeItemPayload) => Promise<void>;
}

/** 解析用户输入的页码字符串（支持 "185"、"12, 15, 185-188"、中文逗号/空格） */
export function parseTargetPagesInput(raw: string): {
  pages: number[];
  error: string | null;
} {
  const trimmed = raw.trim();
  if (!trimmed) return { pages: [], error: null };

  const tokens = trimmed
    .replace(/[，、；;]/g, ",")
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean);

  const result = new Set<number>();
  for (const tok of tokens) {
    if (tok.includes("-")) {
      const parts = tok.split("-").map((s) => s.trim());
      if (parts.length !== 2) {
        return { pages: [], error: `页码区间格式无效：“${tok}”，请使用如 185-187` };
      }
      const start = Number(parts[0]);
      const end = Number(parts[1]);
      if (
        !Number.isInteger(start) ||
        !Number.isInteger(end) ||
        start <= 0 ||
        end < start
      ) {
        return { pages: [], error: `页码区间无效：“${tok}”` };
      }
      if (end - start > 10) {
        return { pages: [], error: `单次页码区间过宽：“${tok}”，请控制在 10 页以内` };
      }
      for (let p = start; p <= end; p += 1) result.add(p);
    } else {
      const p = Number(tok);
      if (!Number.isInteger(p) || p <= 0) {
        return { pages: [], error: `页码必须是正整数：“${tok}”` };
      }
      result.add(p);
    }
  }

  const pages = Array.from(result).sort((a, b) => a - b);
  if (pages.length > 10) {
    return { pages: pages.slice(0, 10), error: "单次最多指定 10 个目标页码" };
  }
  return { pages, error: null };
}

export default function ClueModal({
  isOpen,
  mode,
  item,
  onClose,
  onSubmitRecheck,
  onSubmitResume,
}: Props) {
  const toast = useToast();
  const [action, setAction] = useState<"reinvestigate" | "confirm">(
    "reinvestigate",
  );
  const [pagesInput, setPagesInput] = useState("");
  const [hint, setHint] = useState("");
  const [overrideStatus, setOverrideStatus] = useState("");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (isOpen) {
      setAction("reinvestigate");
      setPagesInput("");
      setHint("");
      setOverrideStatus("");
    }
  }, [isOpen, item?.id, mode]);

  const parsedPages = useMemo(
    () => parseTargetPagesInput(pagesInput),
    [pagesInput],
  );

  if (!item) return null;

  const isResume = mode === "resume";
  const currentFinding = findingMeta(item.finding?.status);
  const checkedPages = item.hitl?.checked_pages || [];

  const handleSubmit = async () => {
    if (action === "reinvestigate" && parsedPages.error) {
      toast({ title: parsedPages.error, status: "warning" });
      return;
    }
    setSubmitting(true);
    try {
      if (isResume) {
        await onSubmitResume({
          itemId: item.id,
          action,
          hint: hint.trim() || undefined,
          targetPages:
            action === "reinvestigate" && parsedPages.pages.length > 0
              ? parsedPages.pages
              : undefined,
          overrideStatus:
            action === "confirm" && overrideStatus ? overrideStatus : undefined,
          overrideReason:
            action === "confirm" && hint.trim() ? hint.trim() : undefined,
        });
        toast({
          title:
            action === "reinvestigate"
              ? "已按人工线索重新取证并更新结论"
              : "已确认并更新检查项结论",
          status: "success",
          duration: 2000,
        });
      } else {
        await onSubmitRecheck(item.id, {
          hint: hint.trim() || undefined,
          targetPages:
            parsedPages.pages.length > 0 ? parsedPages.pages : undefined,
        });
        toast({ title: "复检完成", status: "success", duration: 1800 });
      }
      onClose();
    } catch (e: any) {
      toast({
        title: e?.message || (isResume ? "恢复挂起项失败" : "复检失败"),
        status: "error",
      });
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      isOpen={isOpen}
      onClose={submitting ? () => {} : onClose}
      isCentered
      size="md"
      scrollBehavior="inside"
    >
      <ModalOverlay bg="blackAlpha.500" />
      <ModalContent mx={3} borderRadius="14px" maxH="calc(100dvh - 2rem)">
        <ModalHeader
          fontSize="md"
          fontWeight={700}
          color="workbench.text"
          borderBottom="1px solid"
          borderColor="neutral.100"
        >
          {isResume ? "高危项人工协同处理" : "带线索复检"}
        </ModalHeader>
        <ModalCloseButton isDisabled={submitting} />

        <ModalBody py={4}>
          <Flex direction="column" gap={3.5}>
            {/* 检查项概要 */}
            <Box
              bg="neutral.50"
              border="1px solid"
              borderColor="neutral.200"
              borderRadius="md"
              p={3}
            >
              <Flex align="center" gap={2} mb={1} flexWrap="wrap">
                <Text fontSize="13px" fontWeight={600} color="neutral.800" flex={1}>
                  {item.title}
                </Text>
                {item.finding && (
                  <Badge
                    variant="subtle"
                    bg={currentFinding.bg}
                    color={currentFinding.color}
                    fontSize="10px"
                    borderRadius="full"
                    px={2}
                  >
                    当前：{currentFinding.label}
                  </Badge>
                )}
              </Flex>
              {isResume && item.hitl?.reason && (
                <Flex
                  mt={1.5}
                  align="flex-start"
                  gap={1.5}
                  bg="gold.50"
                  border="1px solid"
                  borderColor="gold.200"
                  borderRadius="md"
                  p={2}
                >
                  <Box color="gold.700" mt="2px" flexShrink={0}>
                    <FiAlertCircle size={13} />
                  </Box>
                  <Box fontSize="11px" color="neutral.700">
                    <Text>{item.hitl.reason}</Text>
                    {checkedPages.length > 0 && (
                      <Text mt={1} color="neutral.500">
                        AI 已核查投标页码：
                        {checkedPages.map((p) => `P${p}`).join("、")}
                      </Text>
                    )}
                  </Box>
                </Flex>
              )}
            </Box>

            {/* HITL 模式下提供两种处理方式切换 */}
            {isResume && (
              <Flex
                role="radiogroup"
                aria-label="人工协同处理方式"
                bg="neutral.100"
                p="3px"
                borderRadius="10px"
                gap={1}
              >
                <Button
                  flex={1}
                  size="sm"
                  minH="36px"
                  variant={action === "reinvestigate" ? "solid" : "ghost"}
                  bg={action === "reinvestigate" ? "workbench.control" : "transparent"}
                  color={action === "reinvestigate" ? "workbench.paper" : "neutral.600"}
                  _hover={{
                    bg: action === "reinvestigate" ? "workbench.control" : "neutral.200",
                  }}
                  _focusVisible={{
                    outline: "2px solid",
                    outlineColor: "gold.400",
                    outlineOffset: "2px",
                  }}
                  leftIcon={<FiRefreshCw size={12} />}
                  onClick={() => setAction("reinvestigate")}
                >
                  补充线索重审
                </Button>
                <Button
                  flex={1}
                  size="sm"
                  minH="36px"
                  variant={action === "confirm" ? "solid" : "ghost"}
                  bg={action === "confirm" ? "workbench.control" : "transparent"}
                  color={action === "confirm" ? "workbench.paper" : "neutral.600"}
                  _hover={{
                    bg: action === "confirm" ? "workbench.control" : "neutral.200",
                  }}
                  _focusVisible={{
                    outline: "2px solid",
                    outlineColor: "gold.400",
                    outlineOffset: "2px",
                  }}
                  leftIcon={<FiCheckCircle size={12} />}
                  onClick={() => setAction("confirm")}
                >
                  直接确认结论
                </Button>
              </Flex>
            )}

            {/* 补充线索重审 / 复检表单 */}
            {(!isResume || action === "reinvestigate") && (
              <>
                <FormControl isInvalid={Boolean(parsedPages.error)}>
                  <FormLabel fontSize="xs" fontWeight={600} color="neutral.600" mb={1}>
                    目标投标页码（可选）
                  </FormLabel>
                  <Input
                    size="sm"
                    value={pagesInput}
                    onChange={(e) => setPagesInput(e.target.value)}
                    placeholder="如：185 或 185, 186 或 185-188"
                    borderRadius="8px"
                    _focusVisible={{
                      borderColor: "gold.400",
                      boxShadow: "0 0 0 1px var(--chakra-colors-gold-400)",
                    }}
                  />
                  <FormHelperText fontSize="11px" color={parsedPages.error ? "error.500" : "neutral.400"}>
                    {parsedPages.error ||
                      "AI 会优先读取指定页的完整原文再结合全书检索引证；留空则由 AI 自主重搜"}
                  </FormHelperText>
                </FormControl>

                <FormControl>
                  <FormLabel fontSize="xs" fontWeight={600} color="neutral.600" mb={1}>
                    线索说明（可选）
                  </FormLabel>
                  <Textarea
                    size="sm"
                    rows={3}
                    value={hint}
                    onChange={(e) => setHint(e.target.value)}
                    placeholder="如：高新技术企业证书扫描件在附件三，证书名称写为“高企认定证书”"
                    borderRadius="8px"
                    _focusVisible={{
                      borderColor: "gold.400",
                      boxShadow: "0 0 0 1px var(--chakra-colors-gold-400)",
                    }}
                  />
                </FormControl>
              </>
            )}

            {/* HITL 直接确认/改判表单 */}
            {isResume && action === "confirm" && (
              <>
                <FormControl>
                  <FormLabel fontSize="xs" fontWeight={600} color="neutral.600" mb={1}>
                    最终结论（可选改判）
                  </FormLabel>
                  <Select
                    size="sm"
                    value={overrideStatus}
                    onChange={(e) => setOverrideStatus(e.target.value)}
                    borderRadius="8px"
                    _focusVisible={{
                      borderColor: "gold.400",
                      boxShadow: "0 0 0 1px var(--chakra-colors-gold-400)",
                    }}
                  >
                    <option value="">保持当前 AI 结论（{currentFinding.label}）</option>
                    <option value="pass">改判为：通过</option>
                    <option value="warning">改判为：需整改</option>
                    <option value="error">改判为：高风险</option>
                    <option value="na">改判为：不适用</option>
                  </Select>
                </FormControl>

                <FormControl>
                  <FormLabel fontSize="xs" fontWeight={600} color="neutral.600" mb={1}>
                    人工确认说明（可选）
                  </FormLabel>
                  <Textarea
                    size="sm"
                    rows={3}
                    value={hint}
                    onChange={(e) => setHint(e.target.value)}
                    placeholder="填写人工核验依据或改判原因，将记录到审核结论与操作日志"
                    borderRadius="8px"
                    _focusVisible={{
                      borderColor: "gold.400",
                      boxShadow: "0 0 0 1px var(--chakra-colors-gold-400)",
                    }}
                  />
                </FormControl>
              </>
            )}
          </Flex>
        </ModalBody>

        <ModalFooter borderTop="1px solid" borderColor="neutral.100" gap={2}>
          <Button
            size="sm"
            variant="ghost"
            onClick={onClose}
            isDisabled={submitting}
          >
            取消
          </Button>
          <Button
            size="sm"
            bg="workbench.control"
            color="workbench.paper"
            borderRadius="8px"
            _hover={{ opacity: 0.92 }}
            _focusVisible={{
              outline: "2px solid",
              outlineColor: "gold.400",
              outlineOffset: "2px",
            }}
            isLoading={submitting}
            isDisabled={action === "reinvestigate" && Boolean(parsedPages.error)}
            onClick={handleSubmit}
          >
            {isResume
              ? action === "reinvestigate"
                ? "按线索恢复重审"
                : "确认并恢复"
              : "开始复检"}
          </Button>
        </ModalFooter>
      </ModalContent>
    </Modal>
  );
}
