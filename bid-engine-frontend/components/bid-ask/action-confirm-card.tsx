"use client";

/* Hallmark · component: ask-action-confirm-card · genre: modern-minimal · theme: BidEngine deep-sea/gold (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 */
import React, { useEffect, useState } from "react";
import {
  Badge,
  Box,
  Button,
  FormControl,
  FormLabel,
  HStack,
  Icon,
  Input,
  Stack,
  Text,
  Textarea,
} from "@chakra-ui/react";
import { FiCheck, FiShield, FiX } from "react-icons/fi";

import type { AskPendingAction } from "@/service/bid-ask";

export function ActionConfirmCard({
  action,
  loading,
  onConfirm,
  onCancel,
}: {
  action: AskPendingAction;
  loading: boolean;
  onConfirm: (_editedArgs: Record<string, any>) => void;
  onCancel: () => void;
}) {
  const [args, setArgs] = useState<Record<string, any>>(action.args || {});

  useEffect(() => {
    setArgs(action.args || {});
  }, [action]);

  const patch = (key: string, value: string) =>
    setArgs((prev) => ({ ...prev, [key]: value }));

  return (
    <Box
      p={4}
      borderRadius="14px"
      bg="white"
      border="1px solid"
      borderColor="gold.300"
      boxShadow="sm"
    >
      <HStack spacing={2} mb={2} justify="space-between" wrap="wrap">
        <HStack spacing={2}>
          <Box
            w="28px"
            h="28px"
            borderRadius="8px"
            bg="gold.50"
            color="gold.700"
            display="flex"
            alignItems="center"
            justifyContent="center"
            flexShrink={0}
          >
            <Icon as={FiShield} boxSize={4} />
          </Box>
          <Text fontWeight="760" fontSize="sm" color="workbench.text">
            {action.title || "操作确认"}
          </Text>
        </HStack>
        <Badge
          bg="gold.100"
          color="gold.800"
          borderRadius="full"
          px={2.5}
          py={0.5}
          fontSize="11px"
          textTransform="none"
        >
          待您确认执行
        </Badge>
      </HStack>

      <Text fontSize="sm" color="workbench.muted" lineHeight="1.7" mb={3}>
        {action.summary}
      </Text>

      {action.tool_name === "trigger_intel_parse" && (
        <Stack spacing={3} mb={4}>
          <FormControl>
            <FormLabel fontSize="xs" color="workbench.muted" mb={1}>
              拟预填的解析项目名称
            </FormLabel>
            <Input
              size="sm"
              minH="40px"
              borderRadius="8px"
              value={String(args.project_name || "")}
              onChange={(e) => patch("project_name", e.target.value)}
              isDisabled={loading}
              _focusVisible={{
                borderColor: "gold.500",
                boxShadow: "0 0 0 2px var(--chakra-colors-gold-300)",
              }}
            />
          </FormControl>
        </Stack>
      )}

      {action.tool_name === "add_analysis_follow" && (
        <Stack spacing={3} mb={4}>
          <FormControl>
            <FormLabel fontSize="xs" color="workbench.muted" mb={1}>
              关注点标题
            </FormLabel>
            <Input
              size="sm"
              minH="40px"
              borderRadius="8px"
              value={String(args.title || "")}
              onChange={(e) => patch("title", e.target.value)}
              isDisabled={loading}
              _focusVisible={{
                borderColor: "gold.500",
                boxShadow: "0 0 0 2px var(--chakra-colors-gold-300)",
              }}
            />
          </FormControl>
          <FormControl>
            <FormLabel fontSize="xs" color="workbench.muted" mb={1}>
              跟进备注（可选）
            </FormLabel>
            <Textarea
              size="sm"
              rows={2}
              borderRadius="8px"
              value={String(args.remark || "")}
              onChange={(e) => patch("remark", e.target.value)}
              isDisabled={loading}
              _focusVisible={{
                borderColor: "gold.500",
                boxShadow: "0 0 0 2px var(--chakra-colors-gold-300)",
              }}
            />
          </FormControl>
        </Stack>
      )}

      {action.tool_name === "create_bid_from_blueprint" && (
        <Stack spacing={3} mb={4}>
          <FormControl>
            <FormLabel fontSize="xs" color="workbench.muted" mb={1}>
              创建说明（可选）
            </FormLabel>
            <Input
              size="sm"
              minH="40px"
              borderRadius="8px"
              placeholder="例如：资质与业绩评审通过，启动标书编写"
              value={String(args.confirm_note || "")}
              onChange={(e) => patch("confirm_note", e.target.value)}
              isDisabled={loading}
              _focusVisible={{
                borderColor: "gold.500",
                boxShadow: "0 0 0 2px var(--chakra-colors-gold-300)",
              }}
            />
          </FormControl>
        </Stack>
      )}

      <HStack spacing={2.5} justify="flex-end" wrap="wrap">
        <Button
          size="sm"
          minH="44px"
          px={4}
          variant="outline"
          borderColor="neutral.300"
          leftIcon={<FiX aria-hidden />}
          isDisabled={loading}
          onClick={onCancel}
          _focusVisible={{
            boxShadow: "0 0 0 2px var(--chakra-colors-gold-400)",
          }}
        >
          取消
        </Button>
        <Button
          size="sm"
          minH="44px"
          px={5}
          bg="workbench.control"
          color="white"
          leftIcon={<FiCheck aria-hidden />}
          isLoading={loading}
          loadingText="执行中"
          onClick={() => onConfirm(args)}
          _hover={{ bg: "primary.700" }}
          _active={{ transform: "scale(0.98)" }}
          _focusVisible={{
            boxShadow: "0 0 0 2px var(--chakra-colors-gold-400)",
          }}
        >
          确认执行
        </Button>
      </HStack>
    </Box>
  );
}
