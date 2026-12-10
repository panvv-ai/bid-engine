"use client";

/* Hallmark · component: spec-approval-bar · genre: modern-minimal · theme: chakra-smart-bid (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (primary.700 on primary.50, white on primary.600, gray.700 on white)
 * pre-emit critique: P5 H5 E5 S5 R5 V4
 */
import { useEffect, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Checkbox,
  Collapse,
  Flex,
  IconButton,
  Input,
  Text,
  Textarea,
  Tooltip,
} from "@chakra-ui/react";
import {
  FiCheck,
  FiChevronDown,
  FiChevronUp,
  FiImage,
  FiPlus,
  FiTrash2,
} from "react-icons/fi";
import { LuSparkles } from "react-icons/lu";
import type {
  SpecApprovalEvent,
  SpecApprovalMaterialSelector,
  SpecApprovalPoint,
} from "@/service/bid-gen";

type Props = {
  specEvent: SpecApprovalEvent;
  submitting: boolean;
  errorMsg?: string | null;
  onConfirm: (payload: {
    points: SpecApprovalPoint[];
    selectedMaterialIds: number[];
    selectedMaterials: SpecApprovalMaterialSelector[];
    extraInstruction: string;
  }) => void;
};

function materialCompositeKey(materialType: string, materialId: number): string {
  return `${(materialType || "").trim().toLowerCase()}:${materialId}`;
}

const MATERIAL_TYPE_LABEL: Record<string, string> = {
  qualification: "资质",
  performance: "业绩",
  template: "模板",
};

const inputSx = {
  bg: "white",
  borderColor: "gray.200",
  borderRadius: "md",
  _hover: { borderColor: "primary.300" },
  _focusVisible: {
    borderColor: "primary.500",
    boxShadow: "0 0 0 2px var(--chakra-colors-primary-400)",
    outline: "none",
  },
  _disabled: { bg: "gray.50", color: "gray.400", cursor: "not-allowed" },
};

export default function SpecApprovalBar({
  specEvent,
  submitting,
  errorMsg,
  onConfirm,
}: Props) {
  const [expanded, setExpanded] = useState(true);
  const [points, setPoints] = useState<SpecApprovalPoint[]>([]);
  // 使用 "material_type:material_id" 复合键，避免资质/业绩/模板三张表自增 ID 重叠导致误勾选
  const [selectedMatKeys, setSelectedMatKeys] = useState<string[]>([]);
  const [extraInstruction, setExtraInstruction] = useState("");

  useEffect(() => {
    setPoints(
      (specEvent.spec?.points || []).map((pt) => ({
        title: pt.title || "",
        detail: pt.detail || "",
        evidence_refs: pt.evidence_refs || [],
      })),
    );
    setSelectedMatKeys(
      (specEvent.materials || [])
        .filter((m) => m.material_id > 0)
        .map((m) => materialCompositeKey(m.material_type, m.material_id)),
    );
    setExtraInstruction("");
    setExpanded(true);
  }, [specEvent]);

  const toggleMaterial = (materialType: string, materialId: number) => {
    const key = materialCompositeKey(materialType, materialId);
    setSelectedMatKeys((prev) =>
      prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key],
    );
  };

  const updatePoint = (
    idx: number,
    field: "title" | "detail",
    value: string,
  ) => {
    setPoints((prev) =>
      prev.map((item, i) => (i === idx ? { ...item, [field]: value } : item)),
    );
  };

  const removePoint = (idx: number) => {
    setPoints((prev) => prev.filter((_, i) => i !== idx));
  };

  const addPoint = () => {
    if (points.length >= 8) return;
    setPoints((prev) => [...prev, { title: "", detail: "", evidence_refs: [] }]);
  };

  const handleSubmit = () => {
    const validPoints = points
      .map((pt) => ({
        ...pt,
        title: pt.title.trim(),
        detail: pt.detail.trim(),
      }))
      .filter((pt) => pt.title.length > 0);
    const keySet = new Set(selectedMatKeys);
    const selectedMaterials: SpecApprovalMaterialSelector[] = (
      specEvent.materials || []
    )
      .filter(
        (m) =>
          m.material_id > 0 &&
          keySet.has(materialCompositeKey(m.material_type, m.material_id)),
      )
      .map((m) => ({
        materialType: m.material_type,
        materialId: m.material_id,
      }));
    onConfirm({
      points: validPoints,
      selectedMaterialIds: selectedMaterials.map((m) => m.materialId),
      selectedMaterials,
      extraInstruction: extraInstruction.trim(),
    });
  };

  const scoringRows = specEvent.scoringRows || [];
  const materials = specEvent.materials || [];

  return (
    <Box
      position="sticky"
      top={0}
      zIndex={8}
      mx={4}
      mt={3}
      mb={2}
      bg="white"
      border="1px solid"
      borderColor="gold.300"
      borderRadius="xl"
      boxShadow="0 10px 28px rgba(30,58,95,0.12)"
      overflow="hidden"
    >
      {/* 头部条 */}
      <Flex
        align="center"
        justify="space-between"
        gap={3}
        px={4}
        py={2.5}
        bg="gold.50"
        borderBottom={expanded ? "1px solid" : undefined}
        borderColor="gold.200"
      >
        <Flex align="center" gap={2.5} minW={0}>
          <Flex
            w="7"
            h="7"
            borderRadius="lg"
            align="center"
            justify="center"
            bg="workbench.control"
            color="gold.300"
            flexShrink={0}
          >
            <LuSparkles size={14} />
          </Flex>
          <Box minW={0}>
            <Flex align="center" gap={2} flexWrap="wrap">
              <Text fontSize="sm" fontWeight="700" color="gray.800" noOfLines={1}>
                本章要点与拟引用素材确认 · {specEvent.title}
              </Text>
              <Badge
                colorScheme="yellow"
                bg="gold.100"
                color="primary.700"
                borderRadius="full"
                px={2}
                fontSize="11px"
              >
                精写确认
              </Badge>
            </Flex>
            <Text fontSize="xs" color="gray.600" noOfLines={1}>
              确认或微调要点、勾选需要引用的企业素材后，点击右侧按钮立即动笔撰写
            </Text>
          </Box>
        </Flex>

        <Flex align="center" gap={2} flexShrink={0}>
          <Button
            size="sm"
            bg="primary.600"
            color="white"
            leftIcon={<FiCheck size={14} />}
            isLoading={submitting}
            loadingText="提交中…"
            isDisabled={submitting}
            _hover={{ bg: "primary.700" }}
            _active={{ bg: "primary.800", transform: "scale(0.98)" }}
            _focusVisible={{
              boxShadow: "0 0 0 3px rgba(212,168,83,0.5)",
              outline: "none",
            }}
            onClick={handleSubmit}
          >
            确认并继续生成
          </Button>
          <Tooltip label={expanded ? "收起详情" : "展开详情"}>
            <IconButton
              aria-label={expanded ? "收起确认条" : "展开确认条"}
              size="sm"
              variant="ghost"
              color="gray.600"
              icon={expanded ? <FiChevronUp /> : <FiChevronDown />}
              onClick={() => setExpanded((v) => !v)}
            />
          </Tooltip>
        </Flex>
      </Flex>

      <Collapse in={expanded} animateOpacity>
        <Box px={4} py={3} maxH="48vh" overflowY="auto">
          {errorMsg && (
            <Box
              mb={3}
              px={3}
              py={2}
              borderRadius="md"
              bg="error.50"
              border="1px solid"
              borderColor="error.200"
              color="error.700"
              fontSize="xs"
            >
              {errorMsg}
            </Box>
          )}

          {/* 认领评分项 */}
          {scoringRows.length > 0 && (
            <Box mb={3}>
              <Text fontSize="xs" fontWeight="600" color="gray.600" mb={1.5}>
                本章认领评分项（{scoringRows.length}）
              </Text>
              <Flex gap={1.5} flexWrap="wrap">
                {scoringRows.map((row) => (
                  <Tooltip
                    key={row.ref}
                    label={row.standard || row.item}
                    hasArrow
                    placement="top"
                  >
                    <Badge
                      px={2}
                      py={0.5}
                      borderRadius="md"
                      bg="primary.50"
                      color="primary.700"
                      fontWeight="500"
                      fontSize="xs"
                    >
                      {row.ref} {row.item}
                      {row.score ? `（${row.score}）` : ""}
                    </Badge>
                  </Tooltip>
                ))}
              </Flex>
            </Box>
          )}

          {/* 写作要点编辑 */}
          <Box mb={3}>
            <Flex align="center" justify="space-between" mb={1.5}>
              <Text fontSize="xs" fontWeight="600" color="gray.600">
                本章写作要点（{points.length}）
              </Text>
              <Button
                size="xs"
                variant="ghost"
                color="primary.600"
                leftIcon={<FiPlus size={12} />}
                isDisabled={submitting || points.length >= 8}
                onClick={addPoint}
              >
                新增要点
              </Button>
            </Flex>
            <Flex direction="column" gap={2}>
              {points.map((pt, idx) => (
                <Flex key={idx} gap={2} align="flex-start">
                  <Text
                    fontSize="xs"
                    fontWeight="600"
                    color="gray.400"
                    pt={1.5}
                    w="18px"
                    flexShrink={0}
                  >
                    {idx + 1}.
                  </Text>
                  <Box flex="1" minW={0}>
                    <Flex gap={2} direction={{ base: "column", md: "row" }}>
                      <Input
                        size="xs"
                        placeholder="要点标题"
                        value={pt.title}
                        isDisabled={submitting}
                        w={{ base: "full", md: "220px" }}
                        flexShrink={0}
                        sx={inputSx}
                        onChange={(e) => updatePoint(idx, "title", e.target.value)}
                      />
                      <Input
                        size="xs"
                        placeholder="展开说明（可选）"
                        value={pt.detail}
                        isDisabled={submitting}
                        flex="1"
                        sx={inputSx}
                        onChange={(e) =>
                          updatePoint(idx, "detail", e.target.value)
                        }
                      />
                    </Flex>
                  </Box>
                  <IconButton
                    aria-label="删除要点"
                    size="xs"
                    variant="ghost"
                    color="gray.400"
                    _hover={{ color: "error.500", bg: "error.50" }}
                    icon={<FiTrash2 size={12} />}
                    isDisabled={submitting || points.length <= 1}
                    onClick={() => removePoint(idx)}
                  />
                </Flex>
              ))}
            </Flex>
          </Box>

          {/* 拟引用企业素材 */}
          <Box mb={3}>
            <Text fontSize="xs" fontWeight="600" color="gray.600" mb={1.5}>
              拟引用企业素材（已选 {selectedMatKeys.length}/{materials.length}，已自动过滤过期资质）
            </Text>
            {materials.length === 0 ? (
              <Text fontSize="xs" color="gray.400">
                本章未检索到需直接引用的企业素材卡片，将依据招标事实与条款撰写。
              </Text>
            ) : (
              <Flex gap={2} flexWrap="wrap">
                {materials.map((m) => {
                  const key = materialCompositeKey(m.material_type, m.material_id);
                  const checked = selectedMatKeys.includes(key);
                  return (
                    <Box
                      key={key}
                      px={2.5}
                      py={1.5}
                      borderRadius="lg"
                      border="1px solid"
                      borderColor={checked ? "primary.400" : "gray.200"}
                      bg={checked ? "primary.50" : "neutral.50"}
                      cursor={submitting ? "not-allowed" : "pointer"}
                      transition="border-color 0.15s ease, background-color 0.15s ease"
                      onClick={() => {
                        if (!submitting) toggleMaterial(m.material_type, m.material_id);
                      }}
                    >
                      <Flex align="center" gap={2}>
                        <Checkbox
                          size="sm"
                          colorScheme="primary"
                          isChecked={checked}
                          isDisabled={submitting}
                          pointerEvents="none"
                        />
                        <Box minW={0}>
                          <Flex align="center" gap={1.5}>
                            <Badge
                              fontSize="10px"
                              px={1.5}
                              borderRadius="sm"
                              bg="white"
                              color="primary.700"
                              border="1px solid"
                              borderColor="primary.200"
                            >
                              {m.ref} ·{" "}
                              {MATERIAL_TYPE_LABEL[m.material_type] || "素材"}
                            </Badge>
                            <Text
                              fontSize="xs"
                              fontWeight="600"
                              color="gray.800"
                              noOfLines={1}
                              maxW="200px"
                            >
                              {m.name}
                            </Text>
                            {m.has_images && (
                              <Tooltip
                                label={`含 ${m.image_count || 1} 张可插图证明附件`}
                              >
                                <Box color="gold.600" display="inline-flex">
                                  <FiImage size={12} />
                                </Box>
                              </Tooltip>
                            )}
                          </Flex>
                          {(m.valid_to || m.contract_amount != null) && (
                            <Text fontSize="11px" color="gray.500" mt={0.5}>
                              {m.valid_to ? `有效期至 ${m.valid_to}` : ""}
                              {m.valid_to && m.contract_amount != null
                                ? " · "
                                : ""}
                              {m.contract_amount != null
                                ? `合同额 ${(m.contract_amount / 10000).toFixed(1)} 万元`
                                : ""}
                            </Text>
                          )}
                        </Box>
                      </Flex>
                    </Box>
                  );
                })}
              </Flex>
            )}
          </Box>

          {/* 补充写作指令 */}
          <Box>
            <Text fontSize="xs" fontWeight="600" color="gray.600" mb={1}>
              补充写作指令（可选）
            </Text>
            <Textarea
              size="xs"
              rows={2}
              resize="none"
              placeholder="例如：重点强调本地化驻场响应 SLA，并对比说明微服务的容灾方案"
              value={extraInstruction}
              isDisabled={submitting}
              sx={inputSx}
              onChange={(e) => setExtraInstruction(e.target.value)}
            />
          </Box>
        </Box>
      </Collapse>
    </Box>
  );
}
