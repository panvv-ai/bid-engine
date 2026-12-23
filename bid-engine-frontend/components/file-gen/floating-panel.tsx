"use client";

/* eslint-disable no-nested-ternary */
/* eslint-disable no-unused-vars */
/* Hallmark · component: floating-panel · genre: modern-minimal · theme: chakra-smart-bid (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (neutral.500 on neutral.50, primary.700 on primary.50, white on workbench.control)
 * pre-emit critique: P5 H5 E5 S5 R5 V5
 */
import { useState } from "react";
import {
  Badge,
  Box,
  Button,
  Divider,
  Flex,
  IconButton,
  Input,
  Progress,
  Switch,
  Text,
  Tooltip,
} from "@chakra-ui/react";
import {
  FiBookmark,
  FiCheckCircle,
  FiCheckSquare,
  FiCpu,
  FiDownload,
  FiExternalLink,
  FiFileText,
  FiHelpCircle,
  FiImage,
  FiMaximize2,
  FiMinimize2,
  FiMinus,
  FiPlay,
  FiRotateCw,
  FiStopCircle,
  FiZap,
} from "react-icons/fi";
import { TbFileTypeDocx, TbFileTypePdf } from "react-icons/tb";
import { LuSparkles } from "react-icons/lu";
import { motion } from "framer-motion";
import type { GenMode } from "@/service/bid-gen";
import { isDocumentRootOutline } from "./types";

type PanelGenScope = "full" | "chapter_write" | "chapter_rewrite";

type Props = {
  generating: boolean;
  generationPhase?:
    | "idle"
    | "queued"
    | "running"
    | "awaiting_approval"
    | "reconnecting"
    | "stopping";
  previewDegraded?: boolean;
  progress: { current: number; total: number; pct: number };
  /** 本轮任务范围内的完成数（按章生成/断点续写时与全文进度不同，仅作辅助展示） */
  taskProgress?: { current: number; total: number; pct: number };
  streamTitle?: string;
  streamStageText?: string;
  traceCount?: number;
  traceExpanded?: boolean;
  onToggleTracePanel?: () => void;
  length: string;
  onLengthChange: (v: string) => void;
  enableSpecHitl?: boolean;
  onEnableSpecHitlChange?: (v: boolean) => void;
  isAnonymous?: boolean;
  suggestedAnonymous?: boolean;
  companyName?: string;
  onIsAnonymousChange?: (v: boolean) => void;
  extraForbiddenTerms?: string;
  onExtraForbiddenTermsChange?: (v: string) => void;
  onGenerateAll: () => void;
  onCancel: () => void;
  onExportDocx: () => void;
  onExportPdf: () => void;
  /** 正在进行的导出类型：仅对应按钮渲染 loading（null/undefined = 空闲） */
  exportingType?: "docx" | "pdf" | null;
  /** 是否可生成审核项目（招标来源标书 + status=succeeded） */
  canReview?: boolean;
  /** 是否展示审核入口（仅招标来源标书：tender_file / analysis） */
  showReviewEntry?: boolean;
  /** 已生成的审核项目ID（>0 表示已生成，按钮切换为查看审核项目） */
  reviewProjectId?: number;
  /** 生成审核项目（详情页负责导出 DOCX 并调用 create-from-gen） */
  onCreateReview?: () => void;
  /** 跳转到已生成的审核项目 */
  onViewReview?: (id: number) => void;
  /** 生成审核项目进行中 */
  creatingReview?: boolean;
  materialCount?: number;
  onShowMaterials?: () => void;
  pinned?: boolean;
  onTogglePin?: () => void;
  dragControls?: any;
  compact?: boolean;
  onToggleCompact?: () => void;
  onCollapse?: () => void;
  canCollapse?: boolean;
  /** 当前选中章节（大纲导航中最近选中的章节） */
  activeChapter?: {
    id: number;
    parentId: number;
    title: string;
    genStatus: string;
    source: string;
  } | null;
  /** 项目当前状态（failed 时主按钮与提示切换为断点续写/重试） */
  projectStatus?: string;
  /** 已完成章节数（不含目录根节点） */
  completedChapterCount?: number;
  /** 总业务章节数（不含目录根节点） */
  totalChapterCount?: number;
  /** 章节级 AI 操作：write=生成本章/重新生成（直接触发），rewrite/expand/condense=打开弹层 */
  onChapterAiAction?: (mode: GenMode) => void;
  /** 当前章节是否含子章节（章节级写作会连同子章节一起写） */
  activeChapterHasChildren?: boolean;
};

const DOCX_COLOR = "#2B579A";
const PDF_COLOR = "#E0403C";

// 篇幅档位：口径为全篇商业标书字数下限，同时作用于整篇生成与按章节生成
const LENGTH_OPTIONS = [
  { key: "draft", label: "快速草稿", desc: "5,000 字+" },
  { key: "concise", label: "精简", desc: "8,000 字+" },
  { key: "standard", label: "标准", desc: "20,000 字+" },
  { key: "detailed", label: "详细", desc: "40,000 字+" },
];

const SCOPE_OPTIONS: Array<{ key: PanelGenScope; label: string }> = [
  { key: "full", label: "整篇生成" },
  { key: "chapter_write", label: "按章生成" },
  { key: "chapter_rewrite", label: "按章改写" },
];

const CHAPTER_STATUS_BADGE: Record<
  string,
  { label: string; bg: string; color: string }
> = {
  pending: { label: "待生成", bg: "neutral.100", color: "gray.600" },
  generating: { label: "生成中", bg: "gold.100", color: "primary.700" },
  succeeded: { label: "已生成", bg: "success.50", color: "success.700" },
  failed: { label: "失败", bg: "error.50", color: "error.700" },
};

function StepHeading({
  step,
  title,
  note,
}: {
  step: string;
  title: string;
  note?: string;
}) {
  return (
    <Flex align="center" justify="space-between" gap={1.5} mb={1.5}>
      <Flex align="center" gap={1.5}>
        <Flex
          w="16px"
          h="16px"
          borderRadius="full"
          bg="primary.600"
          color="white"
          fontSize="10px"
          fontWeight="700"
          align="center"
          justify="center"
          flexShrink={0}
        >
          {step}
        </Flex>
        <Text fontSize="xs" fontWeight="700" color="gray.700">
          {title}
        </Text>
      </Flex>
      {note && (
        <Text fontSize="11px" color="gray.400" noOfLines={1}>
          {note}
        </Text>
      )}
    </Flex>
  );
}

export default function FloatingPanel(props: Props) {
  const {
    generating,
    generationPhase = "idle",
    previewDegraded,
    progress,
    taskProgress,
    streamTitle,
    streamStageText,
    traceCount = 0,
    traceExpanded = false,
    onToggleTracePanel,
    length,
    onLengthChange,
    enableSpecHitl = false,
    onEnableSpecHitlChange,
    isAnonymous = false,
    suggestedAnonymous = false,
    companyName,
    onIsAnonymousChange,
    extraForbiddenTerms = "",
    onExtraForbiddenTermsChange,
    onGenerateAll,
    onCancel,
    onExportDocx,
    onExportPdf,
    canReview,
    showReviewEntry = true,
    reviewProjectId,
    onCreateReview,
    onViewReview,
    creatingReview,
    exportingType = null,
    materialCount,
    onShowMaterials,
    pinned,
    onTogglePin,
    dragControls,
    compact,
    onToggleCompact,
    onCollapse,
    canCollapse = true,
    activeChapter,
    projectStatus,
    completedChapterCount = 0,
    totalChapterCount = 0,
    onChapterAiAction,
    activeChapterHasChildren,
  } = props;

  const [genScope, setGenScope] = useState<PanelGenScope>("full");

  const exporting = exportingType !== null;
  const activeIsRoot = isDocumentRootOutline(activeChapter);
  const hasValidChapter = Boolean(activeChapter && !activeIsRoot);
  const chapterDone = activeChapter?.genStatus === "succeeded";
  const currentLengthLabel =
    LENGTH_OPTIONS.find((o) => o.key === length)?.label || "标准";
  const remainingChapters = Math.max(0, totalChapterCount - completedChapterCount);
  const hasBreakpoint =
    totalChapterCount > 0 && completedChapterCount > 0 && remainingChapters > 0;
  const allChaptersDone =
    totalChapterCount > 0 && completedChapterCount >= totalChapterCount;
  const isProjectFailed = projectStatus === "failed";
  // 本轮任务只覆盖部分章节时才额外展示任务计数，避免与全文进度重复
  const taskScopeLabel =
    taskProgress && taskProgress.total > 0 && taskProgress.total !== progress.total
      ? `本轮任务 ${taskProgress.current}/${taskProgress.total} 章`
      : "";

  const phaseLabel =
    generationPhase === "queued"
      ? "排队中"
      : generationPhase === "awaiting_approval"
        ? "等待确认要点"
        : generationPhase === "reconnecting"
          ? "正在重新连接"
          : generationPhase === "stopping"
            ? "正在停止"
            : "正在生成";

  const canRunPrimary = (() => {
    if (generating) return false;
    if (genScope === "full") return !allChaptersDone;
    if (genScope === "chapter_write") return hasValidChapter;
    return hasValidChapter && chapterDone;
  })();

  const primaryButtonLabel = (() => {
    if (genScope === "full") {
      if (allChaptersDone) return "全部章节已完成";
      if (isProjectFailed && hasBreakpoint) {
        return `断点续写剩余 ${remainingChapters} 章（${currentLengthLabel}）`;
      }
      if (isProjectFailed) {
        return `重新整篇生成（${currentLengthLabel}）`;
      }
      if (hasBreakpoint) {
        return `继续生成剩余 ${remainingChapters} 章（${currentLengthLabel}）`;
      }
      return `开始整篇生成（${currentLengthLabel}）`;
    }
    if (genScope === "chapter_write") {
      return `${chapterDone ? "重新生成本章" : "生成本章"}（${currentLengthLabel}）`;
    }
    return `配置并改写本章…（${currentLengthLabel}）`;
  })();

  const handlePrimaryAction = () => {
    if (!canRunPrimary) return;
    if (genScope === "full") {
      onGenerateAll();
    } else if (genScope === "chapter_write") {
      onChapterAiAction?.("write");
    } else {
      onChapterAiAction?.("rewrite");
    }
  };

  return (
    <motion.div
      initial={{ opacity: 0, x: 24 }}
      animate={{ opacity: 1, x: 0 }}
      transition={{ duration: 0.35, ease: "easeOut" }}
    >
      {compact ? (
        /* ===== 缩小模式 — 竖向药丸（写作中与空闲均可缩小，避免遮挡思考/确认面板） ===== */
        <Flex
          direction="column"
          align="center"
          gap={2}
          w="52px"
          py={3}
          bg="workbench.paper"
          border="1px solid"
          borderColor={generating ? "gold.300" : "workbench.line"}
          borderRadius="14px"
          boxShadow="xl"
          cursor="grab"
          _active={{ cursor: "grabbing" }}
          onPointerDown={(e: any) => dragControls?.start(e)}
          userSelect="none"
        >
          {generating ? (
            <>
              <Tooltip
                label={`${phaseLabel} · ${streamTitle || "生成中"}（全文已完成 ${progress.current}/${progress.total} 章${taskScopeLabel ? `，${taskScopeLabel}` : ""}）`}
                placement="left"
              >
                <Flex
                  direction="column"
                  align="center"
                  gap={1}
                  px={1}
                  py={1}
                  borderRadius="lg"
                  bg="gold.50"
                  w="40px"
                >
                  <Box
                    w="2"
                    h="2"
                    borderRadius="full"
                    bg="gold.500"
                    animation="pulse 1.2s infinite"
                  />
                  <Text fontSize="10px" fontWeight="700" color="primary.700">
                    {progress.pct}%
                  </Text>
                </Flex>
              </Tooltip>
              {onToggleTracePanel && (
                <Tooltip
                  label={traceExpanded ? "收起思考过程" : "展开思考与取证过程"}
                  placement="left"
                >
                  <IconButton
                    aria-label="切换思考过程"
                    size="sm"
                    variant="ghost"
                    color={traceExpanded ? "primary.700" : "primary.600"}
                    bg={traceExpanded ? "primary.50" : undefined}
                    _hover={{ bg: "primary.50" }}
                    icon={<FiCpu size="15" />}
                    onPointerDown={(e) => e.stopPropagation()}
                    onClick={onToggleTracePanel}
                  />
                </Tooltip>
              )}
              <Tooltip label="停止生成" placement="left">
                <IconButton
                  aria-label="停止生成"
                  size="sm"
                  variant="ghost"
                  color="error.600"
                  _hover={{ bg: "error.50" }}
                  icon={<FiStopCircle size="15" />}
                  isLoading={generationPhase === "stopping"}
                  isDisabled={generationPhase === "stopping"}
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={onCancel}
                />
              </Tooltip>
              <Divider borderColor="gray.100" w="6" />
              <Tooltip label="折叠到右侧边缘" placement="left">
                <IconButton
                  aria-label="折叠面板"
                  size="sm"
                  variant="ghost"
                  color="neutral.500"
                  _hover={{ color: "gold.600", bg: "gold.50" }}
                  icon={<FiMinus size="14" />}
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={onCollapse}
                />
              </Tooltip>
              <Tooltip label="展开面板" placement="left">
                <IconButton
                  aria-label="展开面板"
                  size="sm"
                  variant="ghost"
                  color="gray.500"
                  _hover={{ color: "primary.600", bg: "primary.50" }}
                  icon={<FiMaximize2 size="14" />}
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={onToggleCompact}
                />
              </Tooltip>
            </>
          ) : (
            <>
              <Tooltip
                label={
                  allChaptersDone
                    ? "全部章节已完成"
                    : hasBreakpoint
                      ? `断点续写剩余 ${remainingChapters} 章（${currentLengthLabel}档）`
                      : `整篇生成（${currentLengthLabel}档）`
                }
                placement="left"
              >
                <IconButton
                  aria-label={hasBreakpoint ? "断点续写" : "整篇生成"}
                  size="sm"
                  variant="ghost"
                  color="primary.600"
                  _hover={{ color: "primary.700", bg: "primary.50" }}
                  icon={
                    hasBreakpoint ? <FiRotateCw size="15" /> : <FiZap size="16" />
                  }
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={onGenerateAll}
                  isDisabled={generating || allChaptersDone}
                />
              </Tooltip>
              <Tooltip
                label={
                  activeChapter
                    ? activeIsRoot
                      ? "目录根节点无需生成正文"
                      : chapterDone
                        ? "按章节改写：重写 / 扩写 / 缩写"
                        : `生成本章（${currentLengthLabel}档）`
                    : "先在左侧大纲中选择章节"
                }
                placement="left"
              >
                <IconButton
                  aria-label="按章节操作"
                  size="sm"
                  variant="ghost"
                  color="gold.600"
                  _hover={{ color: "gold.700", bg: "gold.50" }}
                  icon={<LuSparkles size="15" />}
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={() =>
                    onChapterAiAction?.(chapterDone ? "rewrite" : "write")
                  }
                  isDisabled={generating || !hasValidChapter}
                />
              </Tooltip>
              <Divider borderColor="gray.100" w="6" />
              <Tooltip label="导出 DOCX" placement="left">
                <IconButton
                  aria-label="导出 DOCX"
                  size="sm"
                  variant="ghost"
                  color="gray.500"
                  _hover={{ bg: "gray.50" }}
                  icon={<TbFileTypeDocx size="19" color={DOCX_COLOR} />}
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={onExportDocx}
                  isDisabled={generating || exporting}
                  isLoading={exportingType === "docx"}
                />
              </Tooltip>
              <Tooltip label="导出 PDF" placement="left">
                <IconButton
                  aria-label="导出 PDF"
                  size="sm"
                  variant="ghost"
                  color="gray.500"
                  _hover={{ bg: "gray.50" }}
                  icon={<TbFileTypePdf size="19" color={PDF_COLOR} />}
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={onExportPdf}
                  isDisabled={generating || exporting}
                  isLoading={exportingType === "pdf"}
                />
              </Tooltip>
              <Divider borderColor="gray.100" w="6" />
              <Tooltip label="折叠到右侧边缘" placement="left">
                <IconButton
                  aria-label="折叠面板"
                  size="sm"
                  variant="ghost"
                  color="neutral.500"
                  _hover={{ color: "gold.600", bg: "gold.50" }}
                  icon={<FiMinus size="14" />}
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={onCollapse}
                />
              </Tooltip>
              <Tooltip label="展开面板" placement="left">
                <IconButton
                  aria-label="展开面板"
                  size="sm"
                  variant="ghost"
                  color="gray.400"
                  _hover={{ color: "primary.600", bg: "primary.50" }}
                  icon={<FiMaximize2 size="14" />}
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={onToggleCompact}
                />
              </Tooltip>
            </>
          )}
        </Flex>
      ) : (
        /* ===== 展开模式（引导式 1→2→3→执行 工作流；顶栏胶囊常驻蒙版之上，写作中也可缩小/折叠） ===== */
        <Flex
          direction="column"
          w="304px"
          maxH="calc(100vh - 140px)"
          position="relative"
          overflow="hidden"
          bg="rgba(255,255,255,0.95)"
          backdropFilter="blur(16px)"
          border="1px solid"
          borderColor={generating ? "gold.300" : "primary.100"}
          borderRadius="2xl"
          boxShadow="0 16px 48px rgba(30,58,95,0.16)"
        >
          {/* 标题栏 — 独立于生成蒙版之外，写作中始终可拖动、缩小、折叠或取消钉住 */}
          <Flex
            align="center"
            justify="space-between"
            px={4}
            pt={3.5}
            pb={2.5}
            flexShrink={0}
            borderBottom="1px solid"
            borderColor="gray.100"
            bg="rgba(255,255,255,0.96)"
            position="relative"
            zIndex={4}
            cursor="grab"
            _active={{ cursor: "grabbing" }}
            onPointerDown={(e: any) => dragControls?.start(e)}
            userSelect="none"
          >
            <Flex align="center" gap={2}>
              <Flex
                w="7"
                h="7"
                borderRadius="8px"
                align="center"
                justify="center"
                bg="workbench.control"
                color="gold.300"
              >
                <FiZap />
              </Flex>
              <Text fontSize="sm" fontWeight="700" color="gray.800">
                功能面板
              </Text>
            </Flex>
            <Flex
              align="center"
              gap="0.5"
              px="0.5"
              py="0.5"
              bg="rgba(248,250,252,0.92)"
              border="1px solid"
              borderColor="neutral.200"
              borderRadius="full"
              boxShadow="inset 0 1px 2px rgba(15,23,42,0.04)"
              onPointerDown={(e) => e.stopPropagation()}
            >
              <Tooltip label="缩小为侧边药丸">
                <IconButton
                  aria-label="缩小面板"
                  size="xs"
                  variant="ghost"
                  borderRadius="full"
                  color="neutral.500"
                  icon={<FiMinimize2 size="13" />}
                  onClick={onToggleCompact}
                  _hover={{ color: "primary.600", bg: "primary.50" }}
                  _active={{ transform: "scale(0.92)" }}
                  _focusVisible={{
                    boxShadow: "0 0 0 2px var(--chakra-colors-primary-400)",
                    outline: "none",
                  }}
                />
              </Tooltip>
              <Tooltip label={canCollapse ? "折叠到右侧边缘" : "当前不可折叠"}>
                <IconButton
                  aria-label="折叠面板"
                  size="xs"
                  variant="ghost"
                  borderRadius="full"
                  color="neutral.500"
                  icon={<FiMinus size="13" />}
                  onClick={onCollapse}
                  isDisabled={!canCollapse}
                  _hover={
                    canCollapse
                      ? { color: "gold.600", bg: "gold.50" }
                      : undefined
                  }
                  _active={{ transform: "scale(0.92)" }}
                  _focusVisible={{
                    boxShadow: "0 0 0 2px var(--chakra-colors-primary-400)",
                    outline: "none",
                  }}
                />
              </Tooltip>
              <Tooltip label={pinned ? "取消钉住" : "钉住面板"}>
                <IconButton
                  aria-label={pinned ? "取消钉住" : "钉住面板"}
                  size="xs"
                  variant="ghost"
                  borderRadius="full"
                  color={pinned ? "white" : "primary.600"}
                  bg={pinned ? "primary.600" : "primary.50"}
                  icon={<FiBookmark size="14" />}
                  onClick={onTogglePin}
                  _hover={
                    pinned
                      ? { bg: "primary.700" }
                      : { bg: "primary.100", color: "primary.700" }
                  }
                  _active={{ transform: "scale(0.92)" }}
                  _focusVisible={{
                    boxShadow: "0 0 0 2px var(--chakra-colors-primary-400)",
                    outline: "none",
                  }}
                />
              </Tooltip>
            </Flex>
          </Flex>

          {/* 主体内容区 + 仅覆盖主体区的写作状态蒙版 */}
          <Flex
            direction="column"
            gap={3.5}
            p={4}
            pt={3}
            flex="1"
            minH={0}
            position="relative"
            overflowY={generating ? "hidden" : "auto"}
          >

          {/* ===== Step 1: 生成模式与目标章节 ===== */}
          <Box>
            <StepHeading step="1" title="生成模式" />
            <Flex
              p="3px"
              bg="neutral.100"
              borderRadius="lg"
              gap="3px"
              role="radiogroup"
              aria-label="生成模式"
            >
              {SCOPE_OPTIONS.map((opt) => {
                const selected = genScope === opt.key;
                return (
                  <Button
                    key={opt.key}
                    size="xs"
                    flex="1"
                    h="28px"
                    role="radio"
                    aria-checked={selected}
                    variant="ghost"
                    bg={selected ? "white" : "transparent"}
                    color={selected ? "primary.700" : "gray.600"}
                    fontWeight={selected ? "700" : "500"}
                    boxShadow={
                      selected ? "0 1px 3px rgba(15,23,42,0.1)" : undefined
                    }
                    borderRadius="md"
                    isDisabled={generating}
                    _hover={{
                      bg: selected ? "white" : "rgba(255,255,255,0.6)",
                    }}
                    _focusVisible={{
                      boxShadow: "0 0 0 2px var(--chakra-colors-primary-400)",
                      outline: "none",
                    }}
                    onClick={() => setGenScope(opt.key)}
                  >
                    {opt.label}
                  </Button>
                );
              })}
            </Flex>

            {/* 目标章节引导区（整篇时展示断点续写状态；按章时展示选中章节名或选择提示） */}
            {genScope === "full" ? (
              hasBreakpoint ? (
                <Box
                  mt={2}
                  px={2.5}
                  py={2}
                  borderRadius="lg"
                  border="1px solid"
                  borderColor={isProjectFailed ? "error.200" : "primary.200"}
                  bg={isProjectFailed ? "error.50" : "primary.50"}
                >
                  <Text
                    fontSize="11px"
                    fontWeight="600"
                    color={isProjectFailed ? "error.700" : "primary.700"}
                    lineHeight="1.45"
                  >
                    已完成 {completedChapterCount}/{totalChapterCount} 章 · 支持断点续写
                  </Text>
                  <Text fontSize="11px" color="gray.600" mt={0.5} lineHeight="1.45">
                    自动跳过已完成章节并延续前序口径承诺，直接续写剩余 {remainingChapters} 章。
                  </Text>
                </Box>
              ) : allChaptersDone ? (
                <Text fontSize="11px" color="success.700" mt={2} lineHeight="1.5">
                  全部 {totalChapterCount} 章均已完成；如需精修单章，请切换至“按章生成”或“按章改写”。
                </Text>
              ) : (
                <Text fontSize="11px" color="gray.500" mt={2} lineHeight="1.5">
                  按大纲顺序逐章检索企业素材与招标条款并撰写全部未完成章节，自动保持跨章口径一致。
                </Text>
              )
            ) : (
              <Box
                mt={2}
                px={2.5}
                py={2}
                borderRadius="lg"
                border="1px solid"
                borderColor={hasValidChapter ? "primary.200" : "gold.300"}
                bg={hasValidChapter ? "primary.50" : "gold.50"}
              >
                {!hasValidChapter ? (
                  <Flex align="center" gap={2}>
                    <Box color="gold.700" flexShrink={0}>
                      <FiFileText size={14} />
                    </Box>
                    <Text fontSize="xs" color="gray.700" fontWeight="500">
                      {activeIsRoot
                        ? "当前选中为目录根节点，请在左侧大纲中点选具体业务章节"
                        : "请先在左侧大纲中点击选择一个章节"}
                    </Text>
                  </Flex>
                ) : (
                  <Box>
                    <Flex align="center" justify="space-between" gap={1.5}>
                      <Text fontSize="11px" color="primary.600" fontWeight="600">
                        当前选中章节
                      </Text>
                      {activeChapter && (
                        <Badge
                          fontSize="10px"
                          px={1.5}
                          borderRadius="full"
                          bg={
                            (
                              CHAPTER_STATUS_BADGE[activeChapter.genStatus] ||
                              CHAPTER_STATUS_BADGE.pending
                            ).bg
                          }
                          color={
                            (
                              CHAPTER_STATUS_BADGE[activeChapter.genStatus] ||
                              CHAPTER_STATUS_BADGE.pending
                            ).color
                          }
                          textTransform="none"
                        >
                          {
                            (
                              CHAPTER_STATUS_BADGE[activeChapter.genStatus] ||
                              CHAPTER_STATUS_BADGE.pending
                            ).label
                          }
                        </Badge>
                      )}
                    </Flex>
                    <Tooltip label={activeChapter?.title} openDelay={500}>
                      <Text
                        fontSize="xs"
                        fontWeight="700"
                        color="gray.800"
                        noOfLines={2}
                        mt={0.5}
                      >
                        {activeChapter?.title}
                      </Text>
                    </Tooltip>
                    {genScope === "chapter_write" && activeChapterHasChildren && (
                      <Text fontSize="11px" color="gray.500" mt={0.5}>
                        含子章节，执行时将连同子章节一起生成
                      </Text>
                    )}
                    {genScope === "chapter_rewrite" && !chapterDone && (
                      <Text fontSize="11px" color="warning.700" mt={0.5}>
                        该章节暂无正文，请先切换到“按章生成”完成首轮撰写
                      </Text>
                    )}
                  </Box>
                )}
              </Box>
            )}
          </Box>

          {/* ===== Step 2: 篇幅档位（整篇展示字数下限，按章仅展示档位名） ===== */}
          <Box>
            <StepHeading step="2" title="篇幅档位" />
            <Box
              display="grid"
              gridTemplateColumns="repeat(2, minmax(0, 1fr))"
              gap={1.5}
              role="radiogroup"
              aria-label="篇幅档位"
            >
              {LENGTH_OPTIONS.map((opt) => {
                const selected = length === opt.key;
                const showWordHint = genScope === "full";
                return (
                  <Button
                    key={opt.key}
                    size="sm"
                    w="full"
                    h={showWordHint ? "auto" : "34px"}
                    py={showWordHint ? 1.5 : 0}
                    role="radio"
                    aria-checked={selected}
                    variant={selected ? "solid" : "outline"}
                    bg={selected ? "primary.600" : "white"}
                    color={selected ? "white" : "gray.700"}
                    borderColor={selected ? "primary.600" : "primary.200"}
                    borderRadius="lg"
                    whiteSpace="nowrap"
                    isDisabled={generating}
                    _hover={{ opacity: 0.92 }}
                    _focusVisible={{
                      boxShadow: "0 0 0 2px var(--chakra-colors-primary-400)",
                      outline: "none",
                    }}
                    onClick={() => onLengthChange(opt.key)}
                  >
                    <Flex direction="column" align="center" lineHeight="1.2">
                      <Text fontSize="xs" fontWeight="700">
                        {opt.label}
                      </Text>
                      {showWordHint && (
                        <Text
                          fontSize="10px"
                          opacity={selected ? 0.85 : 0.65}
                          fontWeight="400"
                          mt="2px"
                        >
                          {opt.desc}
                        </Text>
                      )}
                    </Flex>
                  </Button>
                );
              })}
            </Box>
          </Box>

          {/* ===== Step 3: 精写确认与暗标模式开关 ===== */}
          <Box>
            <StepHeading step="3" title="写作选项" note="按需开启" />
            <Flex
              direction="column"
              gap={2}
              p={2.5}
              borderRadius="lg"
              bg="neutral.50"
              border="1px solid"
              borderColor="gray.100"
            >
              <Flex align="center" justify="space-between" gap={2}>
                <Flex align="center" gap={1.5}>
                  <Text fontSize="xs" fontWeight="600" color="gray.700">
                    精写确认
                  </Text>
                  <Tooltip
                    label="开启后，AI 动笔前会先梳理本章写作要点与拟引用素材并暂停，待您审核、增删或补充指令后再继续撰写，适合重点章节精细把控。"
                    placement="left"
                    hasArrow
                    maxW="240px"
                  >
                    <Box
                      as="span"
                      display="inline-flex"
                      alignItems="center"
                      color="gray.400"
                      cursor="help"
                      tabIndex={0}
                      aria-label="精写确认功能说明"
                      _hover={{ color: "primary.600" }}
                      _focusVisible={{
                        color: "primary.600",
                        outline: "none",
                      }}
                    >
                      <FiHelpCircle size={13} />
                    </Box>
                  </Tooltip>
                </Flex>
                <Switch
                  size="sm"
                  colorScheme="primary"
                  isChecked={enableSpecHitl}
                  isDisabled={generating}
                  onChange={(e) => onEnableSpecHitlChange?.(e.target.checked)}
                />
              </Flex>

              <Flex align="center" justify="space-between" gap={2}>
                <Flex align="center" gap={1.5}>
                  <Text fontSize="xs" fontWeight="600" color="gray.700">
                    暗标模式
                  </Text>
                  <Tooltip
                    label="开启后，正文撰写与质检将自动屏蔽投标人企业全称、简称及您补充的违禁词，防止暗标泄密导致废标。"
                    placement="left"
                    hasArrow
                    maxW="240px"
                  >
                    <Box
                      as="span"
                      display="inline-flex"
                      alignItems="center"
                      color="gray.400"
                      cursor="help"
                      tabIndex={0}
                      aria-label="暗标模式功能说明"
                      _hover={{ color: "primary.600" }}
                      _focusVisible={{
                        color: "primary.600",
                        outline: "none",
                      }}
                    >
                      <FiHelpCircle size={13} />
                    </Box>
                  </Tooltip>
                  {suggestedAnonymous && (
                    <Badge
                      fontSize="10px"
                      px={1.5}
                      borderRadius="full"
                      bg="gold.100"
                      color="primary.700"
                    >
                      招标已识别
                    </Badge>
                  )}
                </Flex>
                <Switch
                  size="sm"
                  colorScheme="primary"
                  isChecked={isAnonymous}
                  isDisabled={generating}
                  onChange={(e) => onIsAnonymousChange?.(e.target.checked)}
                />
              </Flex>

              {isAnonymous && (
                <Box>
                  {companyName && (
                    <Text fontSize="11px" color="gray.500" mb={1} noOfLines={1}>
                      已自动屏蔽：{companyName}
                    </Text>
                  )}
                  <Input
                    size="xs"
                    bg="white"
                    borderColor="gray.200"
                    borderRadius="md"
                    placeholder="补充违禁词，逗号分隔（可选）"
                    value={extraForbiddenTerms}
                    isDisabled={generating}
                    _hover={{ borderColor: "primary.300" }}
                    _focusVisible={{
                      borderColor: "primary.400",
                      boxShadow: "0 0 0 2px var(--chakra-colors-primary-400)",
                      outline: "none",
                    }}
                    onChange={(e) =>
                      onExtraForbiddenTermsChange?.(e.target.value)
                    }
                  />
                </Box>
              )}
            </Flex>

            {/* 主执行 CTA */}
            <Button
              w="full"
              mt={2.5}
              minH="42px"
              bg="workbench.control"
              color="workbench.paper"
              borderRadius="xl"
              fontSize="sm"
              fontWeight="600"
              _hover={{
                bg: "workbench.controlRaised",
                transform: "translateY(-1px)",
              }}
              _active={{ transform: "translateY(0)" }}
              _focusVisible={{
                boxShadow: "0 0 0 3px rgba(212,168,83,0.45)",
                outline: "none",
              }}
              leftIcon={
                genScope === "chapter_rewrite" ? (
                  <LuSparkles size="15" />
                ) : genScope === "full" && (hasBreakpoint || isProjectFailed) ? (
                  <FiRotateCw size="14" />
                ) : (
                  <FiPlay size="14" />
                )
              }
              onClick={handlePrimaryAction}
              isDisabled={!canRunPrimary}
            >
              {primaryButtonLabel}
            </Button>
          </Box>

          {/* ===== 下方顺序保持不变：导出 → 审核 → 章节素材 ===== */}
          <Box borderTop="1px solid" borderColor="gray.100" pt={3}>
            <Flex align="center" gap={2} mb={2.5}>
              <Flex
                w="7"
                h="7"
                borderRadius="lg"
                align="center"
                justify="center"
                bg="primary.50"
                color="primary.600"
              >
                <FiDownload />
              </Flex>
              <Text fontSize="sm" fontWeight="700" color="gray.800">
                导出
              </Text>
            </Flex>
            <Flex gap={2}>
              <Button
                flex="1"
                size="sm"
                variant="outline"
                borderColor="primary.200"
                leftIcon={<TbFileTypeDocx color={DOCX_COLOR} />}
                onClick={onExportDocx}
                isDisabled={generating || exporting}
                isLoading={exportingType === "docx"}
                loadingText="导出中…"
              >
                DOCX
              </Button>
              <Button
                flex="1"
                size="sm"
                variant="outline"
                borderColor="primary.200"
                leftIcon={<TbFileTypePdf color={PDF_COLOR} />}
                onClick={onExportPdf}
                isDisabled={generating || exporting}
                isLoading={exportingType === "pdf"}
                loadingText="导出中…"
              >
                PDF
              </Button>
            </Flex>
          </Box>

          {showReviewEntry && (
            <Box borderTop="1px solid" borderColor="gray.100" pt={3}>
              <Flex align="center" justify="space-between" gap={2}>
                <Flex align="center" gap={2} flexShrink={0}>
                  <Flex
                    w="7"
                    h="7"
                    borderRadius="lg"
                    align="center"
                    justify="center"
                    bg="success.50"
                    color="success.600"
                  >
                    <FiCheckCircle />
                  </Flex>
                  <Text fontSize="sm" fontWeight="700" color="gray.800">
                    审核
                  </Text>
                </Flex>
                {reviewProjectId ? (
                  <Button
                    size="xs"
                    variant="outline"
                    borderColor="success.200"
                    colorScheme="success"
                    leftIcon={<FiExternalLink />}
                    flexShrink={0}
                    onClick={() => onViewReview?.(reviewProjectId)}
                  >
                    查看审核项目
                  </Button>
                ) : (
                  <Tooltip
                    label={
                      canReview
                        ? "生成审核项目（自动带出关联招标文件与当前标书）"
                        : "仅从招标文件创建且已完成的标书可生成审核项目"
                    }
                    hasArrow
                  >
                    <Button
                      size="xs"
                      colorScheme="success"
                      leftIcon={<FiCheckSquare />}
                      flexShrink={0}
                      onClick={onCreateReview}
                      isDisabled={!canReview || generating}
                      isLoading={creatingReview}
                      loadingText="创建中…"
                    >
                      生成审核项目
                    </Button>
                  </Tooltip>
                )}
              </Flex>
            </Box>
          )}

          <Box borderTop="1px solid" borderColor="gray.100" pt={3}>
            <Flex
              align="center"
              gap={2}
              cursor="pointer"
              onClick={onShowMaterials}
            >
              <Flex
                w="7"
                h="7"
                borderRadius="lg"
                align="center"
                justify="center"
                bg="gold.50"
                color="gold.600"
              >
                <FiImage />
              </Flex>
              <Text fontSize="sm" fontWeight="700" color="gray.800" flex="1">
                章节素材
              </Text>
              <Tooltip label="已生成章节数">
                <Flex
                  align="center"
                  justify="center"
                  minW="6"
                  h="6"
                  px={1}
                  borderRadius="full"
                  bg="gold.100"
                  color="gold.700"
                  fontSize="xs"
                  fontWeight="700"
                >
                  {materialCount ?? 0}
                </Flex>
              </Tooltip>
            </Flex>
          </Box>

          <Text
            fontSize="xs"
            color="gray.400"
            borderTop="1px solid"
            borderColor="gray.100"
            pt={2.5}
          >
            生成期间编辑器自动锁定；顶部可随时展开查看 AI 写作思考与取证过程
          </Text>

          {/* 生成中毛玻璃遮罩 */}
          {generating && (
            <Flex
              position="absolute"
              inset="0"
              direction="column"
              align="center"
              justify="center"
              gap={3}
              zIndex={2}
              bg="rgba(255,255,255,0.72)"
              backdropFilter="blur(12px)"
              px={4}
              pointerEvents="auto"
            >
              <Flex
                align="center"
                gap={2}
                fontSize="sm"
                fontWeight="600"
                color="gray.700"
              >
                <Box
                  w="2"
                  h="2"
                  borderRadius="full"
                  bg="gold.500"
                  animation="pulse 1.2s infinite"
                  flexShrink={0}
                />
                <Text noOfLines={2}>
                  {phaseLabel} · {streamTitle || "等待任务状态…"}
                </Text>
              </Flex>
              {streamStageText && (
                <Text
                  fontSize="xs"
                  color="primary.700"
                  textAlign="center"
                  noOfLines={2}
                >
                  {streamStageText}
                </Text>
              )}
              <Progress
                value={progress.pct}
                size="sm"
                w="full"
                colorScheme="gold"
                borderRadius="full"
                hasStripe
                isAnimated
              />
              <Text
                fontSize="xs"
                color="gray.500"
                sx={{ fontVariantNumeric: "tabular-nums" }}
              >
                全文已完成 {progress.current}/{progress.total} 章 · {progress.pct}%
              </Text>
              {taskScopeLabel && (
                <Text
                  fontSize="11px"
                  color="gray.400"
                  mt={-1.5}
                  sx={{ fontVariantNumeric: "tabular-nums" }}
                >
                  {taskScopeLabel}
                </Text>
              )}
              {onToggleTracePanel && (
                <Button
                  size="xs"
                  variant="outline"
                  bg="white"
                  borderColor="primary.200"
                  color="primary.700"
                  leftIcon={<FiCpu size="13" />}
                  _hover={{ bg: "primary.50" }}
                  onClick={onToggleTracePanel}
                >
                  {traceExpanded
                    ? "收起思考过程"
                    : `查看思考与取证过程${traceCount > 0 ? `（${traceCount} 步）` : ""}`}
                </Button>
              )}
              {previewDegraded && (
                <Text fontSize="xs" color="warning.700" textAlign="center">
                  实时预览异常，后台生成仍在继续，完成后将自动恢复正文
                </Text>
              )}
              <Button
                size="sm"
                variant="solid"
                colorScheme="error"
                leftIcon={<FiStopCircle />}
                onClick={onCancel}
                mt={1}
                isLoading={generationPhase === "stopping"}
                loadingText="正在停止"
                isDisabled={generationPhase === "stopping"}
              >
                停止生成
              </Button>
            </Flex>
          )}
          </Flex>
        </Flex>
      )}
    </motion.div>
  );
}
