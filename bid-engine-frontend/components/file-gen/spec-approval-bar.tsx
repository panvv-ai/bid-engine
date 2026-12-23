"use client";

/* Hallmark · component: spec-approval-bar · genre: modern-minimal · theme: chakra-smart-bid (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (primary.700 on primary.50, white on primary.600, error.700 on error.50, gray.700 on white)
 * pre-emit critique: P5 H5 E5 S5 R5 V5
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
  Stack,
  Text,
  Textarea,
  Tooltip,
} from "@chakra-ui/react";
import {
  FiAlertTriangle,
  FiBookmark,
  FiCheck,
  FiChevronDown,
  FiChevronUp,
  FiFolder,
  FiImage,
  FiPlus,
  FiRefreshCw,
  FiTrash2,
  FiUploadCloud,
} from "react-icons/fi";
import { LuSparkles } from "react-icons/lu";
import type {
  GapResolutionItem,
  MissingMaterialGap,
  SpecApprovalEvent,
  SpecApprovalMaterialSelector,
  SpecApprovalPoint,
} from "@/service/bid-gen";
import QuickMaterialModal, {
  type QuickMaterialSelection,
} from "./quick-material-modal";

type GapChoice = {
  action: "bind_material" | "placeholder";
  materialType?: string;
  materialId?: number;
  materialName?: string;
  source?: "uploaded" | "library";
  forcePlaceImage?: boolean;
};

type Props = {
  specEvent: SpecApprovalEvent;
  submitting: boolean;
  rechecking?: boolean;
  errorMsg?: string | null;
  onRecheckMaterials?: () => void;
  onConfirm: (payload: {
    points: SpecApprovalPoint[];
    selectedMaterialIds: number[];
    selectedMaterials: SpecApprovalMaterialSelector[];
    gapResolutions: GapResolutionItem[];
    autoPlaceholderAll: boolean;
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
  rechecking = false,
  errorMsg,
  onRecheckMaterials,
  onConfirm,
}: Props) {
  const [expanded, setExpanded] = useState(true);
  const [points, setPoints] = useState<SpecApprovalPoint[]>([]);
  const [selectedMatKeys, setSelectedMatKeys] = useState<string[]>([]);
  const [gapChoices, setGapChoices] = useState<Record<string, GapChoice>>({});
  const [autoPlaceholderAll, setAutoPlaceholderAll] = useState(false);
  const [extraInstruction, setExtraInstruction] = useState("");
  const [modalTarget, setModalTarget] = useState<{
    gap: MissingMaterialGap;
    defaultTab: "upload" | "library";
  } | null>(null);

  const missingMaterials = specEvent.missingMaterials || [];
  const alreadyPlacedMaterials = specEvent.alreadyPlacedMaterials || [];
  const scoringRows = specEvent.scoringRows || [];
  const materials = specEvent.materials || [];
  const recheckCount = Number(specEvent.recheckCount || 0);
  const interruptType =
    specEvent.interruptType ||
    (missingMaterials.length > 0 ? "material_gap" : "spec_approval");
  const isMaterialGapOnly = interruptType === "material_gap";
  const hasMissing = missingMaterials.length > 0;
  const busy = submitting || rechecking;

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
    // 默认每个缺失项先处于“预留占位”态，用户可一键补传或选已有素材覆盖
    const initChoices: Record<string, GapChoice> = {};
    for (const gap of specEvent.missingMaterials || []) {
      initChoices[gap.need_id] = { action: "placeholder" };
    }
    setGapChoices(initChoices);
    setAutoPlaceholderAll(false);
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

  const handleGapModalComplete = (selection: QuickMaterialSelection) => {
    if (!modalTarget) return;
    const needId = modalTarget.gap.need_id;
    setGapChoices((prev) => ({
      ...prev,
      [needId]: {
        action: "bind_material",
        materialType: selection.materialType,
        materialId: selection.materialId,
        materialName: selection.name,
        source: selection.source,
        forcePlaceImage: true,
      },
    }));
  };

  const handleSelectPlaceholder = (needId: string) => {
    setGapChoices((prev) => ({
      ...prev,
      [needId]: { action: "placeholder" },
    }));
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
    const selectedMaterials: SpecApprovalMaterialSelector[] = materials
      .filter(
        (m) =>
          m.material_id > 0 &&
          keySet.has(materialCompositeKey(m.material_type, m.material_id)),
      )
      .map((m) => ({
        materialType: m.material_type,
        materialId: m.material_id,
      }));

    const gapResolutions: GapResolutionItem[] = missingMaterials.map((gap) => {
      const choice = gapChoices[gap.need_id] || { action: "placeholder" };
      if (choice.action === "bind_material" && choice.materialId) {
        return {
          needId: gap.need_id,
          needKey: gap.need_key,
          name: gap.name,
          reason: gap.reason,
          necessity: gap.necessity || "required",
          action: "bind_material",
          materialType: choice.materialType || gap.material_type,
          materialId: choice.materialId,
          forcePlaceImage: Boolean(choice.forcePlaceImage),
        };
      }
      return {
        needId: gap.need_id,
        needKey: gap.need_key,
        name: gap.name,
        reason: gap.reason,
        necessity: gap.necessity || "required",
        action: "placeholder",
      };
    });

    onConfirm({
      points: validPoints,
      selectedMaterialIds: selectedMaterials.map((m) => m.materialId),
      selectedMaterials,
      gapResolutions,
      autoPlaceholderAll,
      extraInstruction: extraInstruction.trim(),
    });
  };

  const boundCount = missingMaterials.filter(
    (g) => gapChoices[g.need_id]?.action === "bind_material",
  ).length;
  const placeholderCount = missingMaterials.length - boundCount;

  const headerTitle = hasMissing
    ? `缺少所需素材，已暂停写作 · ${specEvent.title}`
    : `本章要点与拟引用素材确认 · ${specEvent.title}`;
  const headerSubtitle = hasMissing
    ? "请为每项缺失素材选择补传到素材库、从库中选用，或预留待补占位后再继续写作；如已在素材库模块上传，可点击右侧重新检索"
    : "确认或微调要点、勾选需要引用的企业素材后，点击右侧按钮立即动笔撰写";

  return (
    <>
      <Box
        position="sticky"
        top={0}
        zIndex={8}
        mx={4}
        mt={3}
        mb={2}
        bg="white"
        border="1px solid"
        borderColor={hasMissing ? "warning.300" : "gold.300"}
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
          bg={hasMissing ? "warning.50" : "gold.50"}
          borderBottom={expanded ? "1px solid" : undefined}
          borderColor={hasMissing ? "warning.200" : "gold.200"}
          flexWrap="wrap"
        >
          <Flex align="center" gap={2.5} minW={0} flex="1">
            <Flex
              w="7"
              h="7"
              borderRadius="lg"
              align="center"
              justify="center"
              bg={hasMissing ? "warning.500" : "workbench.control"}
              color={hasMissing ? "white" : "gold.300"}
              flexShrink={0}
            >
              {hasMissing ? <FiAlertTriangle size={14} /> : <LuSparkles size={14} />}
            </Flex>
            <Box minW={0}>
              <Flex align="center" gap={2} flexWrap="wrap">
                <Text fontSize="sm" fontWeight="700" color="gray.800" noOfLines={1}>
                  {headerTitle}
                </Text>
                {hasMissing && (
                  <Badge
                    bg="error.100"
                    color="error.700"
                    borderRadius="full"
                    px={2}
                    fontSize="11px"
                  >
                    缺少 {missingMaterials.length} 项素材
                  </Badge>
                )}
                {!isMaterialGapOnly && (
                  <Badge
                    bg="gold.100"
                    color="primary.700"
                    borderRadius="full"
                    px={2}
                    fontSize="11px"
                  >
                    精写确认
                  </Badge>
                )}
              </Flex>
              <Text fontSize="xs" color="gray.600" noOfLines={2}>
                {headerSubtitle}
              </Text>
            </Box>
          </Flex>

          <Flex align="center" gap={2} flexShrink={0} flexWrap="wrap">
            {hasMissing && onRecheckMaterials && (
              <Tooltip
                label="若您已在“企业素材库”模块手动上传了新素材，点此同步索引并重新检测"
                hasArrow
              >
                <Button
                  size="sm"
                  variant="outline"
                  bg="white"
                  borderColor="primary.300"
                  color="primary.700"
                  leftIcon={<FiRefreshCw size={13} />}
                  isLoading={rechecking}
                  loadingText="重新扫描中…"
                  isDisabled={busy}
                  _hover={{ bg: "primary.50", borderColor: "primary.400" }}
                  _active={{ bg: "primary.100", transform: "scale(0.98)" }}
                  onClick={onRecheckMaterials}
                >
                  素材库已更新，重新检索
                </Button>
              </Tooltip>
            )}
            <Button
              size="sm"
              bg="primary.600"
              color="white"
              leftIcon={<FiCheck size={14} />}
              isLoading={submitting}
              loadingText="提交中…"
              isDisabled={busy}
              _hover={{ bg: "primary.700" }}
              _active={{ bg: "primary.800", transform: "scale(0.98)" }}
              _focusVisible={{
                boxShadow: "0 0 0 3px rgba(212,168,83,0.5)",
                outline: "none",
              }}
              onClick={handleSubmit}
            >
              {hasMissing
                ? boundCount > 0 && placeholderCount > 0
                  ? `绑定 ${boundCount} 项 · 占位 ${placeholderCount} 项，继续写作`
                  : boundCount === missingMaterials.length
                    ? "已补齐素材，继续写作"
                    : `预留 ${placeholderCount} 处占位并继续写作`
                : "确认并继续生成"}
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
          <Box px={4} py={3} maxH="52vh" overflowY="auto">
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

            {hasMissing && recheckCount > 0 && (
              <Box
                mb={3}
                px={3}
                py={2}
                borderRadius="md"
                bg="warning.50"
                border="1px solid"
                borderColor="warning.300"
                color="warning.800"
                fontSize="xs"
              >
                已完成第 {recheckCount} 次素材库索引扫描，当前仍有{" "}
                <strong>{missingMaterials.length}</strong>{" "}
                项素材尚未匹配到，请继续补传、手动从库中指定，或选择预留占位。
              </Box>
            )}

            {/* 缺失素材处置区（最高优显眼呈现） */}
            {hasMissing && (
              <Box mb={3.5}>
                <Flex align="center" justify="space-between" mb={2} flexWrap="wrap" gap={2}>
                  <Text fontSize="xs" fontWeight="700" color="gray.800">
                    本章缺少的素材（{missingMaterials.length} 项）
                  </Text>
                  <Checkbox
                    size="sm"
                    colorScheme="primary"
                    isChecked={autoPlaceholderAll}
                    isDisabled={busy}
                    onChange={(e) => setAutoPlaceholderAll(e.target.checked)}
                  >
                    <Text fontSize="xs" color="gray.600">
                      本次生成后续章节若再缺素材，均自动预留占位（不再暂停）
                    </Text>
                  </Checkbox>
                </Flex>

                <Stack spacing={2}>
                  {missingMaterials.map((gap) => {
                    const choice = gapChoices[gap.need_id] || { action: "placeholder" };
                    const isBound =
                      choice.action === "bind_material" && Boolean(choice.materialId);
                    const isPlaceholder = !isBound;
                    return (
                      <Box
                        key={gap.need_id}
                        px={3}
                        py={2.5}
                        borderRadius="lg"
                        border="1px solid"
                        borderColor={isBound ? "success.300" : "warning.200"}
                        bg={isBound ? "success.50" : "neutral.50"}
                        transition="border-color 0.15s ease, background-color 0.15s ease"
                      >
                        <Flex
                          align={{ base: "flex-start", md: "center" }}
                          justify="space-between"
                          direction={{ base: "column", md: "row" }}
                          gap={2.5}
                        >
                          <Box minW={0} flex="1">
                            <Flex align="center" gap={1.5} flexWrap="wrap">
                              <Badge
                                fontSize="10px"
                                px={1.5}
                                borderRadius="sm"
                                bg="white"
                                color="primary.700"
                                border="1px solid"
                                borderColor="primary.200"
                              >
                                {MATERIAL_TYPE_LABEL[gap.material_type] || "证明素材"}
                              </Badge>
                              <Badge
                                fontSize="10px"
                                px={1.5}
                                borderRadius="sm"
                                bg={gap.necessity === "recommended" ? "gray.100" : "error.100"}
                                color={gap.necessity === "recommended" ? "gray.600" : "error.700"}
                              >
                                {gap.necessity === "recommended" ? "建议举证" : "必交 / 评分要求"}
                              </Badge>
                              <Text fontSize="xs" fontWeight="700" color="gray.800">
                                {gap.name}
                              </Text>
                            </Flex>
                            {gap.reason && (
                              <Text fontSize="11px" color="gray.600" mt={1}>
                                需求依据：{gap.reason}
                              </Text>
                            )}
                            {isBound ? (
                              <Flex align="center" gap={1} mt={1} color="success.700">
                                <FiCheck size={12} />
                                <Text fontSize="11px" fontWeight="600">
                                  {choice.source === "uploaded"
                                    ? `已补传并入库：${choice.materialName}`
                                    : `已指定素材：${choice.materialName}`}
                                </Text>
                              </Flex>
                            ) : (
                              <Flex align="center" gap={1} mt={1} color="warning.700">
                                <FiBookmark size={11} />
                                <Text fontSize="11px">
                                  当前处置：将在正文对应位置预留“待补素材占位块”，后续可一键补图
                                </Text>
                              </Flex>
                            )}
                          </Box>

                          <Flex align="center" gap={1.5} flexShrink={0} flexWrap="wrap">
                            <Button
                              size="xs"
                              bg="primary.600"
                              color="white"
                              leftIcon={<FiUploadCloud size={12} />}
                              isDisabled={busy}
                              _hover={{ bg: "primary.700" }}
                              onClick={() =>
                                setModalTarget({ gap, defaultTab: "upload" })
                              }
                            >
                              现场补传
                            </Button>
                            <Button
                              size="xs"
                              variant="outline"
                              bg="white"
                              borderColor="gray.300"
                              color="gray.700"
                              leftIcon={<FiFolder size={12} />}
                              isDisabled={busy}
                              _hover={{ bg: "gray.50", borderColor: "primary.300" }}
                              onClick={() =>
                                setModalTarget({ gap, defaultTab: "library" })
                              }
                            >
                              从库中选
                            </Button>
                            <Button
                              size="xs"
                              variant={isPlaceholder ? "solid" : "ghost"}
                              bg={isPlaceholder ? "warning.100" : undefined}
                              color={isPlaceholder ? "warning.800" : "gray.600"}
                              leftIcon={<FiBookmark size={12} />}
                              isDisabled={busy}
                              _hover={{ bg: "warning.200" }}
                              onClick={() => handleSelectPlaceholder(gap.need_id)}
                            >
                              预留占位
                            </Button>
                          </Flex>
                        </Flex>
                      </Box>
                    );
                  })}
                </Stack>
              </Box>
            )}

            {/* 已在前序章节贴图提示（解释为何本章不再重复贴图） */}
            {alreadyPlacedMaterials.length > 0 && (
              <Box
                mb={3}
                px={3}
                py={2}
                borderRadius="lg"
                bg="primary.50"
                border="1px solid"
                borderColor="primary.100"
              >
                <Text fontSize="11px" color="primary.700">
                  去重防滥插：以下素材已在前序章节插入过原图，本章将自动改为文字交叉引用，避免重复贴图：
                  {alreadyPlacedMaterials
                    .map((a) => `“${a.name}”（已贴于${a.placed_in_chapter}）`)
                    .join("、")}
                </Text>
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

            {/* 写作要点编辑（精写确认模式展示，纯缺素材模式可折叠避免干扰） */}
            {!isMaterialGapOnly && (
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
                    isDisabled={busy || points.length >= 8}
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
                            isDisabled={busy}
                            w={{ base: "full", md: "220px" }}
                            flexShrink={0}
                            sx={inputSx}
                            onChange={(e) => updatePoint(idx, "title", e.target.value)}
                          />
                          <Input
                            size="xs"
                            placeholder="展开说明（可选）"
                            value={pt.detail}
                            isDisabled={busy}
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
                        isDisabled={busy || points.length <= 1}
                        onClick={() => removePoint(idx)}
                      />
                    </Flex>
                  ))}
                </Flex>
              </Box>
            )}

            {/* 已匹配的企业素材 */}
            {materials.length > 0 && (
              <Box mb={3}>
                <Text fontSize="xs" fontWeight="600" color="gray.600" mb={1.5}>
                  本章已匹配素材（已选 {selectedMatKeys.length}/{materials.length}，已过滤过期与无关素材）
                </Text>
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
                        cursor={busy ? "not-allowed" : "pointer"}
                        transition="border-color 0.15s ease, background-color 0.15s ease"
                        onClick={() => {
                          if (!busy) toggleMaterial(m.material_type, m.material_id);
                        }}
                      >
                        <Flex align="center" gap={2}>
                          <Checkbox
                            size="sm"
                            colorScheme="primary"
                            isChecked={checked}
                            isDisabled={busy}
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
                              {m.already_placed_in ? (
                                <Badge fontSize="10px" bg="gray.100" color="gray.600">
                                  已贴图 · 仅引用
                                </Badge>
                              ) : m.has_images ? (
                                <Tooltip
                                  label={`含 ${m.image_count || 1} 张可插图证明附件`}
                                >
                                  <Box color="gold.600" display="inline-flex">
                                    <FiImage size={12} />
                                  </Box>
                                </Tooltip>
                              ) : null}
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
              </Box>
            )}

            {/* 补充写作指令 */}
            {!isMaterialGapOnly && (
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
                  isDisabled={busy}
                  sx={inputSx}
                  onChange={(e) => setExtraInstruction(e.target.value)}
                />
              </Box>
            )}
          </Box>
        </Collapse>
      </Box>

      {/* 现场补传 / 从素材库选用弹窗 */}
      <QuickMaterialModal
        isOpen={Boolean(modalTarget)}
        defaultTab={modalTarget?.defaultTab || "upload"}
        suggestedName={modalTarget?.gap.name || ""}
        suggestedType={modalTarget?.gap.material_type || "qualification"}
        reason={modalTarget?.gap.reason || ""}
        onClose={() => setModalTarget(null)}
        onComplete={handleGapModalComplete}
      />
    </>
  );
}
