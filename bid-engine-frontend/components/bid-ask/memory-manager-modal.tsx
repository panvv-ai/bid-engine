"use client";

/* Hallmark · component: ask-memory-manager-modal · genre: modern-minimal · theme: BidEngine deep-sea/gold (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · empty · error
 */
import React, { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Flex,
  HStack,
  IconButton,
  Input,
  Modal,
  ModalBody,
  ModalCloseButton,
  ModalContent,
  ModalFooter,
  ModalHeader,
  ModalOverlay,
  Skeleton,
  Stack,
  Text,
  Wrap,
  WrapItem,
  useToast,
} from "@chakra-ui/react";
import { FiPlus, FiTrash2 } from "react-icons/fi";
import ThemedSelect from "@/components/common/themed-select";

import {
  deleteAskMemory,
  listAskMemories,
  upsertAskMemory,
  type AskMemoryItem,
} from "@/service/bid-ask";

const CATEGORY_OPTIONS: Array<{
  value: AskMemoryItem["category"];
  label: string;
  scheme: string;
}> = [
  { value: "redline", label: "拒投红线", scheme: "red" },
  { value: "industry", label: "主营行业", scheme: "blue" },
  { value: "company_profile", label: "企业画像", scheme: "purple" },
  { value: "preference", label: "回答偏好", scheme: "gray" },
];

const QUICK_PRESETS = [
  "垫资比例超过 30% 的项目一律提示不投",
  "预算低于 50 万元的项目直接提示谨慎放弃",
  "不接受未明确验收回款周期的纯垫资项目",
];

export function MemoryManagerModal({
  isOpen,
  onClose,
  onChanged,
}: {
  isOpen: boolean;
  onClose: () => void;
  onChanged?: () => void;
}) {
  const toast = useToast();
  const [items, setItems] = useState<AskMemoryItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [deletingKey, setDeletingKey] = useState<string | null>(null);
  const [category, setCategory] = useState<AskMemoryItem["category"]>("redline");
  const [content, setContent] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = await listAskMemories();
      setItems(list);
    } catch (err: any) {
      toast({
        status: "error",
        title: "读取偏好规则失败",
        description: err?.response?.data?.message || err?.message || "请稍后重试",
      });
    } finally {
      setLoading(false);
    }
  }, [toast]);

  useEffect(() => {
    if (isOpen) load();
  }, [isOpen, load]);

  const handleAdd = async (textOverride?: string) => {
    const val = (textOverride ?? content).trim();
    if (!val) return;
    setSaving(true);
    try {
      await upsertAskMemory({ category, content: val });
      if (!textOverride) setContent("");
      await load();
      onChanged?.();
      toast({ status: "success", title: "已保存到长期投标规则，后续新会话自动生效" });
    } catch (err: any) {
      toast({
        status: "error",
        title: "保存失败",
        description: err?.response?.data?.message || err?.message || "请稍后重试",
      });
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (key: string) => {
    setDeletingKey(key);
    try {
      await deleteAskMemory(key);
      setItems((prev) => prev.filter((it) => it.key !== key));
      onChanged?.();
      toast({ status: "info", title: "已移除该规则" });
    } catch (err: any) {
      toast({
        status: "error",
        title: "删除失败",
        description: err?.response?.data?.message || err?.message || "请稍后重试",
      });
    } finally {
      setDeletingKey(null);
    }
  };

  return (
    <Modal
      isOpen={isOpen}
      onClose={onClose}
      size="xl"
      isCentered
      scrollBehavior="inside"
    >
      <ModalOverlay />
      <ModalContent maxH="86dvh" borderRadius="16px">
        <ModalHeader pb={2}>
          <Text fontWeight="780" fontSize="lg" color="workbench.text">
            长期投标红线与偏好记忆
          </Text>
          <Text mt={1} fontSize="xs" fontWeight="400" color="workbench.muted">
            设置后将在您所有情报评标与问标会话中自动生效；也可以在对话中直接说“以后预算低于 50 万的项目直接提示不投”。
          </Text>
        </ModalHeader>
        <ModalCloseButton />
        <ModalBody>
          <Stack spacing={4}>
            <Box
              p={3.5}
              borderRadius="12px"
              bg="workbench.canvas"
              border="1px solid"
              borderColor="workbench.line"
            >
              <Flex gap={2} direction={{ base: "column", sm: "row" }}>
                <ThemedSelect
                  size="lg"
                  w={{ base: "full", sm: "140px" }}
                  flexShrink={0}
                  menuMinW={148}
                  ariaLabel="规则分类"
                  value={category}
                  options={CATEGORY_OPTIONS.map((opt) => ({
                    value: opt.value,
                    label: opt.label,
                  }))}
                  onChange={(next) =>
                    setCategory(next as AskMemoryItem["category"])
                  }
                />
                <Input
                  flex={1}
                  h="44px"
                  bg="white"
                  placeholder="输入一条长期规则，例如：垫资超过 30% 不投"
                  value={content}
                  onChange={(e) => setContent(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && !e.shiftKey) {
                      e.preventDefault();
                      handleAdd();
                    }
                  }}
                />
                <Button
                  h="44px"
                  px={4}
                  bg="workbench.control"
                  color="white"
                  leftIcon={<FiPlus aria-hidden />}
                  isLoading={saving}
                  onClick={() => handleAdd()}
                  _hover={{ bg: "primary.700" }}
                >
                  添加
                </Button>
              </Flex>
              <Wrap spacing={2} mt={3}>
                {QUICK_PRESETS.map((preset) => (
                  <WrapItem key={preset}>
                    <Button
                      size="xs"
                      minH="30px"
                      variant="outline"
                      bg="white"
                      borderColor="neutral.200"
                      color="workbench.muted"
                      fontWeight="500"
                      isDisabled={saving}
                      onClick={() => handleAdd(preset)}
                      _hover={{ borderColor: "primary.400", color: "primary.700" }}
                    >
                      + {preset}
                    </Button>
                  </WrapItem>
                ))}
              </Wrap>
            </Box>

            {loading ? (
              <Stack spacing={2.5}>
                {[0, 1, 2].map((i) => (
                  <Skeleton key={i} height="52px" borderRadius="10px" />
                ))}
              </Stack>
            ) : items.length === 0 ? (
              <Box
                py={8}
                textAlign="center"
                borderRadius="12px"
                border="1px dashed"
                borderColor="workbench.line"
              >
                <Text fontSize="sm" color="workbench.muted">
                  暂未配置长期投标规则。添加您的拒投红线后，AI 评标时会自动对照预警。
                </Text>
              </Box>
            ) : (
              <Stack spacing={2.5}>
                {items.map((item) => {
                  const meta = CATEGORY_OPTIONS.find(
                    (o) => o.value === item.category,
                  );
                  return (
                    <Flex
                      key={item.key}
                      p={3}
                      borderRadius="12px"
                      border="1px solid"
                      borderColor="workbench.line"
                      bg="white"
                      align="center"
                      justify="space-between"
                      gap={3}
                    >
                      <HStack spacing={2.5} minW={0} align="flex-start">
                        <Badge
                          colorScheme={meta?.scheme || "gray"}
                          variant="subtle"
                          borderRadius="md"
                          px={2}
                          py={0.5}
                          flexShrink={0}
                        >
                          {item.category_label || meta?.label || "规则"}
                        </Badge>
                        <Text
                          fontSize="sm"
                          color="workbench.text"
                          lineHeight="1.6"
                          overflowWrap="anywhere"
                        >
                          {item.content}
                        </Text>
                      </HStack>
                      <IconButton
                        aria-label="删除规则"
                        icon={<FiTrash2 />}
                        size="sm"
                        minW="40px"
                        minH="40px"
                        variant="ghost"
                        color="workbench.muted"
                        isLoading={deletingKey === item.key}
                        onClick={() => handleDelete(item.key)}
                        _hover={{ color: "error.600", bg: "error.50" }}
                      />
                    </Flex>
                  );
                })}
              </Stack>
            )}
          </Stack>
        </ModalBody>
        <ModalFooter>
          <Button minH="44px" variant="ghost" onClick={onClose}>
            关闭
          </Button>
        </ModalFooter>
      </ModalContent>
    </Modal>
  );
}
