"use client";

/* eslint-disable no-nested-ternary */

import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import {
  Box,
  Button,
  Flex,
  Grid,
  Input,
  InputGroup,
  InputLeftElement,
  Skeleton,
  Text,
  useDisclosure,
  useToast,
} from "@chakra-ui/react";
import { FiSearch, FiPlus } from "react-icons/fi";

import StatusFilterBar from "@/components/common/status-filter-bar";
import EmptyState from "@/components/common/empty-state";
import InfiniteScrollList from "@/components/common/infinite-scroll";
import DeleteConfirmModal from "@/components/common/delete-confirm-modal";
import DeleteImpactNotice, {
  type AssociatedProjectItem,
} from "@/components/common/delete-impact-notice";
import { useInfiniteList } from "@/hooks/use-infinite-list";
import { useStatusTotals } from "@/hooks/use-status-totals";
import ProjectCard from "@/components/audit/project-card";
import CreateAuditModal from "@/components/audit/create-modal";
import {
  useReviewList,
  useReviewDelete,
  useReviewDeleteImpact,
  useReviewRetryStage,
} from "@/service/audit";
import {
  ReviewProject,
  STAGE_LABELS,
  getRetryableStage,
} from "@/components/audit/types";
import { PageViewport } from "@/components/layout/responsive-page";
import {
  ModuleWorkbenchDeck,
  ModuleWorkbenchHeader,
} from "@/components/common/module-workbench.mjs";
import {
  DataSurface,
  WorkspaceShell,
} from "@/components/analysis/bid-analysis-v3/workspace";

const PAGE_SIZE = 12;
const LIST_URL = "/zb/review/project/list";
const SCROLL_ID = "bid-audit-scroll";

const STATUS_TABS = [
  { key: "", label: "全部", color: "primary.600" },
  { key: "running", label: "审核中", color: "info.500" },
  { key: "succeed", label: "已完成", color: "success.500" },
  { key: "failed", label: "失败", color: "error.500" },
  { key: "cancelled", label: "已取消", color: "neutral.500" },
];

const FLUID_GRID =
  "repeat(auto-fill, minmax(min(100%, clamp(280px, 24vw, 400px)), 1fr))";

export default function BidAuditListPage() {
  const toast = useToast();
  const router = useRouter();

  const [statusFilter, setStatusFilter] = useState("");
  const [keywordInput, setKeywordInput] = useState("");
  const [nameFilter, setNameFilter] = useState("");
  const [deckOpen, setDeckOpen] = useState(false);

  const [deleteTarget, setDeleteTarget] = useState<ReviewProject | null>(null);
  const [deleteImpactGens, setDeleteImpactGens] = useState<
    AssociatedProjectItem[]
  >([]);
  const {
    isOpen: createIsOpen,
    onOpen: createOnOpen,
    onClose: createOnClose,
  } = useDisclosure();
  const {
    isOpen: deleteIsOpen,
    onOpen: deleteOnOpen,
    onClose: deleteOnClose,
  } = useDisclosure();
  const [statsRefreshKey, setStatsRefreshKey] = useState(0);
  const [retryingIds, setRetryingIds] = useState<Set<number>>(() => new Set());
  const quickRefreshTimerRef = useRef<number | null>(null);

  useEffect(
    () => () => {
      if (quickRefreshTimerRef.current) {
        window.clearTimeout(quickRefreshTimerRef.current);
      }
    },
    [],
  );

  const { fetchList } = useReviewList({});
  const { deleteLoading, fetchDelete } = useReviewDelete();
  const { impactLoading: deleteImpactLoading, fetchDeleteImpact } =
    useReviewDeleteImpact();
  const { fetchRetryStage } = useReviewRetryStage();

  useEffect(() => {
    const t = window.setTimeout(() => setNameFilter(keywordInput.trim()), 400);
    return () => window.clearTimeout(t);
  }, [keywordInput]);

  const fetcher = useCallback(
    async (pageNum: number) => {
      const res = await fetchList({
        params: {
          pageNum,
          pageSize: PAGE_SIZE,
          status: statusFilter || undefined,
          name: nameFilter || undefined,
        },
      });
      return {
        items: (res?.data?.data?.list as ReviewProject[]) || [],
        total: res?.data?.data?.total || 0,
      };
    },
    [fetchList, statusFilter, nameFilter],
  );

  const {
    items,
    setItems,
    initialLoading,
    hasMore,
    error,
    loadFirstPage,
    loadMore,
    mergeRefresh,
  } = useInfiniteList<ReviewProject>({
    fetcher,
    pageSize: PAGE_SIZE,
    resetDeps: [statusFilter, nameFilter],
  });

  const { totals, refreshTotals } = useStatusTotals({
    statuses: STATUS_TABS.map((s) => s.key),
    keyword: nameFilter,
    url: LIST_URL,
    refreshKey: statsRefreshKey,
  });

  const hasRunning = useMemo(
    () => items.some((i) => i.status === "running"),
    [items],
  );
  const hasActiveOrFailed = useMemo(
    () => items.some((i) => i.status === "running" || i.status === "failed"),
    [items],
  );
  useEffect(() => {
    if (!hasRunning) return;
    const timer = window.setInterval(() => {
      mergeRefresh();
      refreshTotals();
    }, 5000);
    return () => window.clearInterval(timer);
  }, [hasRunning, mergeRefresh, refreshTotals]);

  // 切回列表标签页时同步一次状态（兜底后台自动重试或详情页操作引起的状态变更）
  useEffect(() => {
    if (!hasActiveOrFailed) return;
    const onVisibility = () => {
      if (document.visibilityState === "visible") {
        mergeRefresh();
        refreshTotals();
      }
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [hasActiveOrFailed, mergeRefresh, refreshTotals]);

  const scheduleQuickRefresh = useCallback(() => {
    if (quickRefreshTimerRef.current) {
      window.clearTimeout(quickRefreshTimerRef.current);
    }
    quickRefreshTimerRef.current = window.setTimeout(() => {
      mergeRefresh();
      refreshTotals();
    }, 2000);
  }, [mergeRefresh, refreshTotals]);

  const refreshAfterMutation = useCallback(() => {
    setStatsRefreshKey((k) => k + 1);
    loadFirstPage();
  }, [loadFirstPage]);

  const handleConfirmDelete = useCallback(async () => {
    if (!deleteTarget) return;
    try {
      const res = await fetchDelete({
        params: { id: deleteTarget.id },
      });
      if (res?.data?.code === 200) {
        toast({ title: "删除成功", status: "success" });
        setDeleteTarget(null);
        deleteOnClose();
        refreshAfterMutation();
      } else {
        toast({ title: res?.data?.msg || "删除失败", status: "error" });
      }
    } catch (e: any) {
      toast({ title: e?.response?.data?.msg || "删除失败", status: "error" });
    }
  }, [
    deleteTarget,
    fetchDelete,
    toast,
    deleteOnClose,
    refreshAfterMutation,
  ]);

  // 卡片内重试：统一用 getRetryableStage 识别断点，并在 200 / 409 场景下都保证局部刷新
  const handleRetry = useCallback(
    async (project: ReviewProject) => {
      const retryStage = getRetryableStage(project);
      if (!retryStage || retryingIds.has(project.id)) return;

      const excludesRunning =
        statusFilter === "failed" || statusFilter === "cancelled";

      const syncOnConflict = async () => {
        toast({
          title: "该项目已在后台执行中，已同步最新状态",
          status: "info",
        });
        refreshTotals();
        if (excludesRunning) {
          await loadFirstPage();
        } else {
          await mergeRefresh();
          scheduleQuickRefresh();
        }
      };

      setRetryingIds((prev) => {
        const next = new Set(prev);
        next.add(project.id);
        return next;
      });
      try {
        const res = await fetchRetryStage({
          url: `/zb/review/project/retry-stage/${project.id}`,
          data: { stage: retryStage },
        });
        if (res?.data?.code === 200) {
          const payload = res?.data?.data || {};
          const targetStage = payload.stage || retryStage;
          const stageLabel =
            STAGE_LABELS[targetStage] || targetStage || "失败阶段";
          if (excludesRunning) {
            // 处于“失败/已取消”筛选页签时，重跑后项目已转入“审核中”，避免卡片滞留且进度冻结
            setItems((prev) => prev.filter((p) => p.id !== project.id));
            toast({
              title: `已从${stageLabel}重跑，项目已移至审核中`,
              status: "success",
            });
            refreshTotals();
          } else {
            // 立即把卡片切回 running 并按基线进度重绘（进度条重新推进），随后由轮询续上
            setItems((prev) =>
              prev.map((p) =>
                p.id === project.id
                  ? {
                      ...p,
                      status: "running",
                      stage: targetStage,
                      progress: payload.progress ?? 0,
                      stage_status: payload.stage_status || p.stage_status,
                      run_count: (p.run_count || 0) + 1,
                      retryable_stage: "",
                      last_error: "",
                      finished_at: null,
                    }
                  : p,
              ),
            );
            toast({
              title: `已从${stageLabel}重跑`,
              status: "success",
            });
            refreshTotals();
            await mergeRefresh();
            scheduleQuickRefresh();
          }
        } else if (res?.data?.code === 409) {
          await syncOnConflict();
        } else {
          toast({ title: res?.data?.msg || "重试失败", status: "error" });
        }
      } catch (e: any) {
        if (e?.response?.status === 409 || e?.response?.data?.code === 409) {
          await syncOnConflict();
        } else {
          toast({
            title: e?.response?.data?.msg || "重试失败",
            status: "error",
          });
        }
      } finally {
        setRetryingIds((prev) => {
          const next = new Set(prev);
          next.delete(project.id);
          return next;
        });
      }
    },
    [
      retryingIds,
      statusFilter,
      fetchRetryStage,
      toast,
      refreshTotals,
      loadFirstPage,
      mergeRefresh,
      scheduleQuickRefresh,
      setItems,
    ],
  );

  return (
    <PageViewport
      w="full"
      id={SCROLL_ID}
      className="thin-scrollbars"
      bg="workbench.canvas"
    >
      <WorkspaceShell minH="100%">
        <ModuleWorkbenchHeader
          title="标书审核"
          activity={
            totals.running > 0
              ? `当前有 ${totals.running} 个项目审核中`
              : undefined
          }
        />

        <ModuleWorkbenchDeck
          title="在交付前，把风险逐项定位到原文"
          description="同时提交招标文件与投标文件，审核结果会按风险等级汇总，并保留原文定位依据。"
          expanded={deckOpen}
          onToggle={() => setDeckOpen((value) => !value)}
          action={
            <Flex gap={2} w={{ base: "full", md: "auto" }} direction={{ base: "column", md: "row" }}>
              <Button
                onClick={() => router.push("/bid-audit/rules")}
                minH="44px"
                px={5}
                w={{ base: "full", md: "auto" }}
                variant="outline"
                color="workbench.paper"
                borderColor="whiteAlpha.600"
                whiteSpace="nowrap"
                _hover={{ bg: "whiteAlpha.200" }}
                _focusVisible={{
                  outline: "2px solid",
                  outlineColor: "gold.300",
                  outlineOffset: "3px",
                }}
              >
                审核规则库
              </Button>
              <Button
                leftIcon={<FiPlus />}
                onClick={createOnOpen}
                minH="44px"
                px={6}
                w={{ base: "full", md: "auto" }}
                bg="workbench.paper"
                color="workbench.control"
                border="1px solid"
                borderColor="whiteAlpha.600"
                whiteSpace="nowrap"
                _hover={{ bg: "gold.50", transform: "translateY(-1px)" }}
                _active={{ transform: "translateY(0)" }}
                _focusVisible={{
                  outline: "2px solid",
                  outlineColor: "gold.300",
                  outlineOffset: "3px",
                }}
              >
                创建审核
              </Button>
            </Flex>
          }
        >
          {["合规性", "一致性", "完整性", "竞争力", "规范与版式"].map((label) => (
            <Flex
              key={label}
              align="center"
              gap={1.5}
              px={2.5}
              py={1}
              borderRadius="full"
              bg="workbench.controlRaised"
            >
              <Box w="6px" h="6px" borderRadius="full" bg="gold.400" />
              <Text>{label}</Text>
            </Flex>
          ))}
        </ModuleWorkbenchDeck>

        <Flex
          mt={6}
          justify="space-between"
          align={{ base: "stretch", lg: "center" }}
          direction={{ base: "column", lg: "row" }}
          gap={3}
          mb={5}
        >
          <StatusFilterBar
            options={STATUS_TABS}
            value={statusFilter}
            counts={totals}
            onChange={setStatusFilter}
          />
          <InputGroup w={{ base: "full", lg: "320px" }} flexShrink={0}>
            <InputLeftElement h="44px" pointerEvents="none">
              <FiSearch color="var(--chakra-colors-workbench-muted)" />
            </InputLeftElement>
            <Input
              placeholder="搜索项目名称"
              value={keywordInput}
              onChange={(e) => setKeywordInput(e.target.value)}
              h="44px"
              pl="40px"
              borderRadius="10px"
              bg="workbench.paper"
              border="1px solid"
              borderColor="workbench.line"
              _hover={{ borderColor: "neutral.300" }}
              _focusVisible={{
                borderColor: "workbench.control",
                boxShadow: "none",
                outline: "2px solid",
                outlineColor: "gold.400",
                outlineOffset: "2px",
              }}
            />
          </InputGroup>
        </Flex>

        {initialLoading ? (
          <Grid templateColumns={FLUID_GRID} gap={4} alignItems="start">
            {Array.from({ length: 6 }).map((_, i) => (
              <DataSurface key={i} p={5} minH="330px">
                <Skeleton h="20px" w="42%" />
                <Skeleton mt={5} h="110px" borderRadius="11px" />
                <Skeleton mt={5} h="16px" w="72%" />
              </DataSurface>
            ))}
          </Grid>
        ) : error ? (
          <EmptyState title="加载失败" description={error} />
        ) : items.length === 0 ? (
          <EmptyState
            title="还没有审核项目"
            description="上传招标文件与投标文件，或从标书生成项目一键发起"
            action={
              <Button colorScheme="primary" size="sm" onClick={createOnOpen}>
                创建第一个审核
              </Button>
            }
          />
        ) : (
          <InfiniteScrollList
            dataLength={items.length}
            hasMore={hasMore}
            loadMore={loadMore}
            scrollableTarget={SCROLL_ID}
            loader={
              <Flex justify="center" py={4}>
                <Skeleton h="120px" w="60%" borderRadius="xl" />
              </Flex>
            }
          >
            {/* 卡片高度随内容变化（运行中带进度区块更高），按内容对齐避免拉伸出空白 */}
            <Grid templateColumns={FLUID_GRID} gap={4} alignItems="start">
              {items.map((p) => (
                <ProjectCard
                  key={p.id}
                  project={p}
                  retrying={retryingIds.has(p.id)}
                  onRetry={handleRetry}
                  onDelete={(proj) => {
                    setDeleteTarget(proj);
                    setDeleteImpactGens([]);
                    deleteOnOpen();
                    if (proj.source_bid_gen_project_id > 0) {
                      fetchDeleteImpact({ params: { id: proj.id } })
                        .then((res) => {
                          const rows = (res?.data?.data?.bid_gen_projects ||
                            []) as AssociatedProjectItem[];
                          setDeleteImpactGens(rows);
                        })
                        .catch(() => {
                          setDeleteImpactGens([]);
                        });
                    }
                  }}
                />
              ))}
            </Grid>
          </InfiniteScrollList>
        )}
      </WorkspaceShell>

      <CreateAuditModal
        isOpen={createIsOpen}
        onClose={createOnClose}
        onCreated={refreshAfterMutation}
      />
      <DeleteConfirmModal
        isOpen={deleteIsOpen}
        onClose={() => {
          setDeleteTarget(null);
          setDeleteImpactGens([]);
          deleteOnClose();
        }}
        title="删除审核项目"
        description={
          <>
            <Text color="neutral.700">
              确定删除“
              <Text as="span" fontWeight="700" color="workbench.text">
                {deleteTarget?.name || ""}
              </Text>
              ”吗？将同时彻底清理检查项、检索索引、审核状态、操作记录与上传文件，且不可恢复。
            </Text>
            <DeleteImpactNotice
              loading={deleteImpactLoading}
              groups={[
                {
                  label: "关联的来源标书生成项目",
                  items: deleteImpactGens,
                },
              ]}
            />
          </>
        }
        isLoading={deleteLoading}
        handleConfirm={handleConfirmDelete}
      />
    </PageViewport>
  );
}
