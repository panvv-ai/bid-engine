"use client";

/* Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V4 */
/* Hallmark · component: pre-delivery-check-drawer · genre: modern-minimal · theme: smart-bid (existing tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (workbench.text on workbench.paper, error.700 on error.50, warning.700 on warning.50, success.700 on success.50)
 */
import { useState } from "react";
import {
  Badge,
  Box,
  Button,
  Collapse,
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerFooter,
  DrawerHeader,
  DrawerOverlay,
  Flex,
  IconButton,
  Skeleton,
  Stack,
  Text,
} from "@chakra-ui/react";
import {
  FiAlertTriangle,
  FiArrowRight,
  FiCheckCircle,
  FiChevronDown,
  FiChevronUp,
  FiRefreshCw,
  FiShield,
  FiX,
} from "react-icons/fi";
import type { PreDeliveryCheckReport } from "./types";

type Props = {
  isOpen: boolean;
  onClose: () => void;
  loading: boolean;
  errorMessage?: string;
  report: PreDeliveryCheckReport | null;
  isAnonymous: boolean;
  onRefresh: () => void;
  onJumpToChapter: (outlineId: number, title?: string) => void;
};

const SCORING_STATUS_META: Record<
  string,
  { label: string; bg: string; color: string }
> = {
  covered: { label: "已覆盖", bg: "success.50", color: "success.700" },
  partial: { label: "部分覆盖", bg: "warning.50", color: "warning.700" },
  unwritten: { label: "未写作", bg: "error.50", color: "error.700" },
  unbound: { label: "未绑定", bg: "neutral.100", color: "gray.600" },
};

export default function PreDeliveryCheckDrawer({
  isOpen,
  onClose,
  loading,
  errorMessage,
  report,
  isAnonymous,
  onRefresh,
  onJumpToChapter,
}: Props) {
  const [scoringExpanded, setScoringExpanded] = useState(false);

  const summary = report?.summary;
  const placeholders = report?.placeholders || [];
  const blindHits = report?.blindBidHits || [];
  const consistencies = report?.consistencies || [];
  const scoringAudit = report?.scoringAudit;

  return (
    <Drawer isOpen={isOpen} onClose={onClose} placement="right" size="md">
      <DrawerOverlay bg="blackAlpha.500" backdropFilter="blur(2px)" />
      <DrawerContent bg="workbench.canvas" maxW="520px">
        <DrawerHeader
          px={5}
          py={4}
          bg="workbench.paper"
          borderBottom="1px solid"
          borderColor="workbench.line"
        >
          <Flex align="center" gap={2.5} pr={8}>
            <Flex
              w="8"
              h="8"
              borderRadius="lg"
              align="center"
              justify="center"
              bg="primary.600"
              color="white"
              flexShrink={0}
            >
              <FiShield size={16} />
            </Flex>
            <Box minW={0}>
              <Text
                fontSize="md"
                fontWeight="700"
                color="workbench.text"
                fontStyle="normal"
              >
                交付前全篇体检
              </Text>
              <Text fontSize="xs" color="workbench.muted">
                占位符 · 暗标防泄密 · 跨章口径一致 · 评分项覆盖核对
              </Text>
            </Box>
          </Flex>
          <IconButton
            aria-label="关闭体检面板"
            icon={<FiX />}
            size="sm"
            variant="ghost"
            color="workbench.muted"
            position="absolute"
            top={4}
            right={4}
            _hover={{ bg: "neutral.100", color: "workbench.text" }}
            _focusVisible={{
              outline: "2px solid",
              outlineColor: "gold.400",
              outlineOffset: "2px",
            }}
            _active={{ bg: "neutral.200" }}
            onClick={onClose}
          />
        </DrawerHeader>

        <DrawerBody px={4} py={4} overflowY="auto">
          {loading && (
            <Stack spacing={3}>
              <Skeleton height="64px" borderRadius="xl" />
              <Skeleton height="110px" borderRadius="xl" />
              <Skeleton height="110px" borderRadius="xl" />
              <Skeleton height="110px" borderRadius="xl" />
            </Stack>
          )}

          {!loading && errorMessage && (
            <Box
              p={4}
              borderRadius="xl"
              bg="error.50"
              border="1px solid"
              borderColor="error.200"
            >
              <Flex align="center" gap={2} mb={1}>
                <FiAlertTriangle color="var(--chakra-colors-error-600)" />
                <Text fontSize="sm" fontWeight="700" color="error.700">
                  体检未能完成
                </Text>
              </Flex>
              <Text fontSize="xs" color="error.700" lineHeight="1.6">
                {errorMessage}
              </Text>
            </Box>
          )}

          {!loading && !errorMessage && report && summary && (
            <Stack spacing={3.5}>
              {/* 总览结论条 */}
              <Flex
                align="center"
                justify="space-between"
                gap={3}
                p={3.5}
                borderRadius="xl"
                bg={report.passed ? "success.50" : "warning.50"}
                border="1px solid"
                borderColor={report.passed ? "success.200" : "warning.200"}
              >
                <Flex align="center" gap={2.5} minW={0}>
                  <Box
                    color={report.passed ? "success.600" : "warning.600"}
                    flexShrink={0}
                  >
                    {report.passed ? (
                      <FiCheckCircle size={20} />
                    ) : (
                      <FiAlertTriangle size={20} />
                    )}
                  </Box>
                  <Box minW={0}>
                    <Text
                      fontSize="sm"
                      fontWeight="700"
                      color={report.passed ? "success.700" : "warning.800"}
                    >
                      {report.passed
                        ? "全部交付项核验通过，可直接导出标书"
                        : `发现 ${summary.blockingIssueCount} 项待核对问题，建议修复后导出`}
                    </Text>
                    <Text fontSize="xs" color="gray.600" mt={0.5}>
                      基于当前已保存正文与招标解析评分标准实时核对（如需纳入刚编辑内容请先等待自动保存完成）
                    </Text>
                  </Box>
                </Flex>
              </Flex>

              {/* 1. 待补素材占位 */}
              <Box
                p={3.5}
                borderRadius="xl"
                bg="workbench.paper"
                border="1px solid"
                borderColor="workbench.line"
              >
                <Flex align="center" justify="space-between" mb={2}>
                  <Text fontSize="sm" fontWeight="700" color="workbench.text">
                    1. 待补素材占位检查
                  </Text>
                  <Badge
                    px={2}
                    py={0.5}
                    borderRadius="full"
                    fontSize="11px"
                    bg={placeholders.length === 0 ? "success.50" : "error.50"}
                    color={
                      placeholders.length === 0 ? "success.700" : "error.700"
                    }
                  >
                    {placeholders.length === 0
                      ? "全部就绪"
                      : `剩余 ${placeholders.length} 处`}
                  </Badge>
                </Flex>
                {placeholders.length === 0 ? (
                  <Text fontSize="xs" color="workbench.muted">
                    正文中未发现未替换的待补素材占位块。
                  </Text>
                ) : (
                  <Stack spacing={1.5}>
                    {placeholders.map((item, idx) => (
                      <Flex
                        key={`${item.placeholderId || idx}-${item.outlineId}`}
                        align="center"
                        justify="space-between"
                        gap={2}
                        px={2.5}
                        py={2}
                        borderRadius="lg"
                        bg="error.50"
                        border="1px solid"
                        borderColor="error.100"
                      >
                        <Box minW={0}>
                          <Text
                            fontSize="xs"
                            fontWeight="600"
                            color="error.800"
                            noOfLines={1}
                          >
                            {item.name || "证明材料"}
                            {item.mandatory ? "（必交）" : ""}
                          </Text>
                          <Text fontSize="11px" color="gray.600" noOfLines={1}>
                            所在章节：{item.chapterTitle}
                          </Text>
                        </Box>
                        {item.outlineId > 0 && (
                          <Button
                            size="xs"
                            variant="outline"
                            borderColor="error.300"
                            color="error.700"
                            bg="white"
                            flexShrink={0}
                            whiteSpace="nowrap"
                            rightIcon={<FiArrowRight size={12} />}
                            _hover={{ bg: "error.100" }}
                            _focusVisible={{
                              outline: "2px solid",
                              outlineColor: "gold.400",
                            }}
                            onClick={() => {
                              onJumpToChapter(
                                item.outlineId,
                                item.chapterTitle,
                              );
                              onClose();
                            }}
                          >
                            定位
                          </Button>
                        )}
                      </Flex>
                    ))}
                  </Stack>
                )}
              </Box>

              {/* 2. 暗标防泄密扫描 */}
              <Box
                p={3.5}
                borderRadius="xl"
                bg="workbench.paper"
                border="1px solid"
                borderColor="workbench.line"
              >
                <Flex align="center" justify="space-between" mb={2}>
                  <Text fontSize="sm" fontWeight="700" color="workbench.text">
                    2. 暗标防泄密扫描
                  </Text>
                  <Badge
                    px={2}
                    py={0.5}
                    borderRadius="full"
                    fontSize="11px"
                    bg={
                      !isAnonymous
                        ? "neutral.100"
                        : blindHits.length === 0
                          ? "success.50"
                          : "error.50"
                    }
                    color={
                      !isAnonymous
                        ? "gray.600"
                        : blindHits.length === 0
                          ? "success.700"
                          : "error.700"
                    }
                  >
                    {!isAnonymous
                      ? "明标模式"
                      : blindHits.length === 0
                        ? "未检出泄密词"
                        : `检出 ${blindHits.length} 处`}
                  </Badge>
                </Flex>
                {!isAnonymous ? (
                  <Text fontSize="xs" color="workbench.muted">
                    当前未开启暗标模式；若本项目为技术暗标，请在右侧浮动面板开启“暗标模式”后重新体检。
                  </Text>
                ) : blindHits.length === 0 ? (
                  <Text fontSize="xs" color="workbench.muted">
                    封面与正文均未检出企业名称、简称或自定义违禁词，导出时封面投标人与页眉也将自动脱敏。
                  </Text>
                ) : (
                  <Stack spacing={1.5}>
                    {blindHits.map((hit, idx) => (
                      <Flex
                        key={`${hit.term}-${hit.outlineId}-${idx}`}
                        align="center"
                        justify="space-between"
                        gap={2}
                        px={2.5}
                        py={2}
                        borderRadius="lg"
                        bg="error.50"
                        border="1px solid"
                        borderColor="error.100"
                      >
                        <Box minW={0}>
                          <Text fontSize="xs" fontWeight="600" color="error.800">
                            命中违禁词“{hit.term}” · {hit.chapterTitle}
                          </Text>
                          <Text fontSize="11px" color="gray.600" noOfLines={2}>
                            {hit.snippet}
                          </Text>
                        </Box>
                        {hit.outlineId > 0 && (
                          <Button
                            size="xs"
                            variant="outline"
                            borderColor="error.300"
                            color="error.700"
                            bg="white"
                            flexShrink={0}
                            whiteSpace="nowrap"
                            rightIcon={<FiArrowRight size={12} />}
                            _hover={{ bg: "error.100" }}
                            onClick={() => {
                              onJumpToChapter(hit.outlineId, hit.chapterTitle);
                              onClose();
                            }}
                          >
                            定位
                          </Button>
                        )}
                      </Flex>
                    ))}
                  </Stack>
                )}
              </Box>

              {/* 3. 跨章承诺一致性 */}
              <Box
                p={3.5}
                borderRadius="xl"
                bg="workbench.paper"
                border="1px solid"
                borderColor="workbench.line"
              >
                <Flex align="center" justify="space-between" mb={2}>
                  <Text fontSize="sm" fontWeight="700" color="workbench.text">
                    3. 跨章核心承诺一致性
                  </Text>
                  <Badge
                    px={2}
                    py={0.5}
                    borderRadius="full"
                    fontSize="11px"
                    bg={
                      consistencies.length === 0 ? "success.50" : "warning.50"
                    }
                    color={
                      consistencies.length === 0 ? "success.700" : "warning.700"
                    }
                  >
                    {consistencies.length === 0
                      ? "口径一致"
                      : `${consistencies.length} 类分歧`}
                  </Badge>
                </Flex>
                {consistencies.length === 0 ? (
                  <Text fontSize="xs" color="workbench.muted">
                    工期、免费质保期、故障应急响应时间在各章节间未发现数值冲突。
                  </Text>
                ) : (
                  <Stack spacing={2}>
                    {consistencies.map((warn) => (
                      <Box
                        key={warn.category}
                        p={2.5}
                        borderRadius="lg"
                        bg="warning.50"
                        border="1px solid"
                        borderColor="warning.200"
                      >
                        <Text
                          fontSize="xs"
                          fontWeight="700"
                          color="warning.800"
                          mb={1}
                        >
                          {warn.label}
                        </Text>
                        <Text fontSize="11px" color="gray.700" mb={1.5}>
                          {warn.message}
                        </Text>
                        <Stack spacing={1}>
                          {warn.claims.map((cl, idx) => (
                            <Flex
                              key={`${cl.outlineId}-${idx}`}
                              align="center"
                              justify="space-between"
                              gap={2}
                              px={2}
                              py={1}
                              borderRadius="md"
                              bg="white"
                            >
                              <Box minW={0}>
                                <Text
                                  fontSize="11px"
                                  fontWeight="600"
                                  color="gray.800"
                                  noOfLines={1}
                                >
                                  {cl.chapterTitle}：{cl.valueText}
                                </Text>
                                <Text
                                  fontSize="10px"
                                  color="gray.500"
                                  noOfLines={1}
                                >
                                  {cl.snippet}
                                </Text>
                              </Box>
                              {cl.outlineId > 0 && (
                                <Button
                                  size="xs"
                                  variant="ghost"
                                  color="primary.600"
                                  flexShrink={0}
                                  whiteSpace="nowrap"
                                  onClick={() => {
                                    onJumpToChapter(
                                      cl.outlineId,
                                      cl.chapterTitle,
                                    );
                                    onClose();
                                  }}
                                >
                                  查看
                                </Button>
                              )}
                            </Flex>
                          ))}
                        </Stack>
                      </Box>
                    ))}
                  </Stack>
                )}
              </Box>

              {/* 4. 评分标准覆盖核对 */}
              <Box
                p={3.5}
                borderRadius="xl"
                bg="workbench.paper"
                border="1px solid"
                borderColor="workbench.line"
              >
                <Flex align="center" justify="space-between" mb={2}>
                  <Text fontSize="sm" fontWeight="700" color="workbench.text">
                    4. 评分标准覆盖核对
                  </Text>
                  <Badge
                    px={2}
                    py={0.5}
                    borderRadius="full"
                    fontSize="11px"
                    bg={
                      !scoringAudit || scoringAudit.total === 0
                        ? "neutral.100"
                        : summary.scoringUncovered === 0
                          ? "success.50"
                          : "warning.50"
                    }
                    color={
                      !scoringAudit || scoringAudit.total === 0
                        ? "gray.600"
                        : summary.scoringUncovered === 0
                          ? "success.700"
                          : "warning.700"
                    }
                  >
                    {!scoringAudit || scoringAudit.total === 0
                      ? "无评分表数据"
                      : `已覆盖 ${scoringAudit.covered}/${scoringAudit.total}`}
                  </Badge>
                </Flex>

                {!scoringAudit || scoringAudit.total === 0 ? (
                  <Text fontSize="xs" color="workbench.muted">
                    本项目未关联结构化招标评分表，跳过评分项逐条核对。
                  </Text>
                ) : (
                  <>
                    <Flex wrap="wrap" gap={2} mb={2}>
                      <Text fontSize="xs" color="success.700" fontWeight="600">
                        已覆盖 {scoringAudit.covered}
                      </Text>
                      <Text fontSize="xs" color="warning.700" fontWeight="600">
                        部分覆盖 {scoringAudit.partial}
                      </Text>
                      <Text fontSize="xs" color="error.700" fontWeight="600">
                        未写作 {scoringAudit.unwritten}
                      </Text>
                      <Text fontSize="xs" color="gray.600" fontWeight="600">
                        未绑定 {scoringAudit.unbound}
                      </Text>
                    </Flex>
                    <Button
                      size="xs"
                      variant="ghost"
                      color="primary.600"
                      px={1}
                      rightIcon={
                        scoringExpanded ? <FiChevronUp /> : <FiChevronDown />
                      }
                      onClick={() => setScoringExpanded((v) => !v)}
                    >
                      {scoringExpanded
                        ? "收起评分项明细"
                        : `展开全部 ${scoringAudit.items.length} 条评分项明细`}
                    </Button>
                    <Collapse in={scoringExpanded} animateOpacity>
                      <Stack spacing={1.5} mt={2} maxH="280px" overflowY="auto">
                        {scoringAudit.items.map((row) => {
                          const meta =
                            SCORING_STATUS_META[row.status] ||
                            SCORING_STATUS_META.unbound;
                          return (
                            <Flex
                              key={`${row.scoreId}-${row.item}`}
                              align="center"
                              justify="space-between"
                              gap={2}
                              px={2.5}
                              py={1.5}
                              borderRadius="lg"
                              bg="neutral.50"
                              border="1px solid"
                              borderColor="gray.100"
                            >
                              <Box minW={0}>
                                <Flex align="center" gap={1.5}>
                                  <Text
                                    fontSize="11px"
                                    fontWeight="700"
                                    color="primary.700"
                                  >
                                    {row.scoreId}
                                  </Text>
                                  {row.score && (
                                    <Text fontSize="10px" color="gray.500">
                                      ({row.score})
                                    </Text>
                                  )}
                                  <Badge
                                    fontSize="10px"
                                    px={1.5}
                                    borderRadius="full"
                                    bg={meta.bg}
                                    color={meta.color}
                                  >
                                    {meta.label}
                                  </Badge>
                                </Flex>
                                <Text
                                  fontSize="11px"
                                  color="gray.700"
                                  noOfLines={1}
                                  mt={0.5}
                                >
                                  {row.item}
                                </Text>
                                {row.chapterTitle && (
                                  <Text
                                    fontSize="10px"
                                    color="gray.500"
                                    noOfLines={1}
                                  >
                                    响应章节：{row.chapterTitle}
                                  </Text>
                                )}
                              </Box>
                              {row.outlineId > 0 && (
                                <Button
                                  size="xs"
                                  variant="ghost"
                                  color="primary.600"
                                  flexShrink={0}
                                  whiteSpace="nowrap"
                                  onClick={() => {
                                    onJumpToChapter(
                                      row.outlineId,
                                      row.chapterTitle,
                                    );
                                    onClose();
                                  }}
                                >
                                  定位
                                </Button>
                              )}
                            </Flex>
                          );
                        })}
                      </Stack>
                    </Collapse>
                  </>
                )}
              </Box>
            </Stack>
          )}
        </DrawerBody>

        <DrawerFooter
          px={5}
          py={3}
          bg="workbench.paper"
          borderTop="1px solid"
          borderColor="workbench.line"
          gap={2.5}
        >
          <Button
            size="sm"
            variant="outline"
            borderColor="workbench.line"
            color="workbench.text"
            leftIcon={<FiRefreshCw size={13} />}
            isLoading={loading}
            loadingText="核验中…"
            onClick={onRefresh}
            _focusVisible={{
              outline: "2px solid",
              outlineColor: "gold.400",
            }}
          >
            重新体检
          </Button>
          <Button
            size="sm"
            bg="workbench.control"
            color="workbench.paper"
            _hover={{ bg: "workbench.controlRaised" }}
            _focusVisible={{
              outline: "2px solid",
              outlineColor: "gold.400",
            }}
            onClick={onClose}
          >
            完成
          </Button>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
