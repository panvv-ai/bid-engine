"use client";

/* Hallmark · component: delete-impact-notice · genre: modern-minimal · theme: BidEngine deep-sea/gold (locked tokens)
 * Component-scope: skipping macrostructure.
 * states: default · loading · empty · grouped-warning
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V4
 */

import React from "react";
import { Box, HStack, Icon, Skeleton, Text, VStack } from "@chakra-ui/react";
import { FiLink } from "react-icons/fi";

export interface AssociatedProjectItem {
  id: number;
  name: string;
}

export interface DeleteImpactGroup {
  label: string;
  items: AssociatedProjectItem[];
}

interface DeleteImpactNoticeProps {
  loading?: boolean;
  groups: DeleteImpactGroup[];
}

const MAX_PREVIEW_ITEMS = 5;

export default function DeleteImpactNotice({
  loading = false,
  groups,
}: DeleteImpactNoticeProps) {
  const nonEmptyGroups = groups.filter((g) => g.items && g.items.length > 0);

  if (loading) {
    return (
      <Box
        mt={3}
        p={3}
        borderRadius="10px"
        bg="neutral.50"
        border="1px solid"
        borderColor="neutral.200"
      >
        <HStack spacing={2} mb={2}>
          <Icon as={FiLink} color="neutral.500" boxSize={4} />
          <Text fontSize="xs" fontWeight="600" color="neutral.600">
            正在检查关联业务项目...
          </Text>
        </HStack>
        <Skeleton h="14px" w="78%" borderRadius="6px" />
      </Box>
    );
  }

  if (nonEmptyGroups.length === 0) {
    return null;
  }

  const totalCount = nonEmptyGroups.reduce((acc, g) => acc + g.items.length, 0);

  return (
    <Box
      mt={3}
      p={3.5}
      borderRadius="10px"
      bg="gold.50"
      border="1px solid"
      borderColor="gold.200"
    >
      <HStack align="flex-start" spacing={2}>
        <Icon as={FiLink} mt="2px" color="gold.700" boxSize={4} flexShrink={0} />
        <VStack align="stretch" spacing={2} flex={1} minW={0}>
          <Text fontSize="sm" fontWeight="700" color="workbench.text">
            检测到 {totalCount} 个关联的独立业务项目
          </Text>
          {nonEmptyGroups.map((group) => {
            const visible = group.items.slice(0, MAX_PREVIEW_ITEMS);
            const overflow = group.items.length - visible.length;
            return (
              <Box key={group.label} minW={0}>
                <Text fontSize="xs" fontWeight="600" color="gold.800" mb={1}>
                  {group.label}（{group.items.length} 个）
                </Text>
                <VStack align="stretch" spacing={0.5} pl={2}>
                  {visible.map((item) => (
                    <Text
                      key={`${group.label}-${item.id}`}
                      fontSize="xs"
                      color="neutral.700"
                      noOfLines={1}
                      title={item.name}
                    >
                      • {item.name || `项目 #${item.id}`}
                    </Text>
                  ))}
                  {overflow > 0 && (
                    <Text fontSize="xs" color="neutral.500">
                      等共 {group.items.length} 个项目
                    </Text>
                  )}
                </VStack>
              </Box>
            );
          })}
          <Text fontSize="xs" color="neutral.700" lineHeight="short">
            确认删除后，系统将自动解除与上述项目的关联，不会删除这些关联项目。
          </Text>
        </VStack>
      </HStack>
    </Box>
  );
}
