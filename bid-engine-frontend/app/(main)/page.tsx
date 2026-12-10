"use client";

/* Hallmark · macrostructure: Bento Grid · genre: modern-minimal · theme: deep-sea-workbench (preserved tokens)
 * audience: C端专业投标/售前人员 · use: 投标全链路态势总览与一键续办驾驶舱 · tone: technical, restrained
 * motion: hover lift + press scale (<=200ms) · zero fabricated metrics · native SVG telemetry
 * contrast: pass (40-41) · mobile: verified 320/375/414/768px (minmax(0,1fr), no two-line clickable labels)
 */
/* Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V5 */
import { useCallback, useMemo, useState } from "react";
import NextLink from "next/link";
import {
  Box,
  Button,
  Flex,
  Grid,
  HStack,
  Icon,
  Link,
  Text,
  VStack,
} from "@chakra-ui/react";
import { FiAlertTriangle, FiRefreshCw } from "react-icons/fi";

import { PageContent, PageViewport } from "@/components/layout/responsive-page";
import CommandHeader from "@/components/home/command-header";
import ModulePipeline from "@/components/home/module-pipeline";
import WorkstreamPanel from "@/components/home/workstream-panel";
import UsageTelemetry from "@/components/home/usage-telemetry";
import { useAppContext } from "@/contexts/app-context";
import {
  type HomePeriod,
  type HomeWorkModuleFilter,
  type HomeWorkStatusFilter,
  useHomeLLMConfigStatus,
  useHomeRecentWork,
  useHomeStats,
  useHomeTelemetry,
} from "@/service/home";
import { HOME_MODULE_LABELS } from "./home-modules.mjs";

const MODULE_LABELS = HOME_MODULE_LABELS as Record<string, string>;

export default function DashboardPage() {
  const { userProfile } = useAppContext() as any;
  const [period, setPeriod] = useState<HomePeriod>("month");
  const [trendDays, setTrendDays] = useState<7 | 30>(7);
  const [workStatus, setWorkStatus] = useState<HomeWorkStatusFilter>("all");
  const [workModule, setWorkModule] = useState<HomeWorkModuleFilter>("all");

  const { statsData, statsLoading, statsError, refreshStats } =
    useHomeStats(period);
  const {
    recentItems,
    recentCounts,
    recentLoading,
    recentError,
    refreshRecent,
  } = useHomeRecentWork(workStatus, workModule, 15);
  const { telemetryData, telemetryLoading, telemetryError, refreshTelemetry } =
    useHomeTelemetry(period, trendDays);
  const { llmStatus, llmStatusError, refreshLLMStatus } =
    useHomeLLMConfigStatus();

  const missingModuleNames = useMemo(
    () =>
      (llmStatus?.missing_modules || []).map(
        (key) => MODULE_LABELS[key] || key,
      ),
    [llmStatus?.missing_modules],
  );

  const handleFocusActiveWork = useCallback(() => {
    setWorkStatus("active");
    if (typeof document !== "undefined") {
      document
        .getElementById("home-workstream")
        ?.scrollIntoView({ behavior: "smooth", block: "start" });
    }
  }, []);

  return (
    <PageViewport bg="workbench.canvas">
      <PageContent py={{ base: 4, md: 6 }}>
        <VStack spacing={{ base: 4, md: 5 }} align="stretch">
          {/* 1. 深海指挥顶栏（问候 + 实时态势 + 周期切换 + 4 槽全局遥测） */}
          <CommandHeader
            userName={userProfile?.name || "用户"}
            period={period}
            onPeriodChange={setPeriod}
            summary={statsData?.summary}
            intelStat={statsData?.tender_intel}
            loading={statsLoading}
            failed={Boolean(statsError)}
            onFocusActiveWork={handleFocusActiveWork}
          />

          {/* 紧凑模型配置提醒条（仅在缺失配置时显示） */}
          {missingModuleNames.length > 0 && (
            <Flex
              align={{ base: "flex-start", md: "center" }}
              justify="space-between"
              direction={{ base: "column", md: "row" }}
              gap={2.5}
              px={4}
              py={2.5}
              border="1px solid"
              borderColor="warning.300"
              borderRadius="12px"
              bg="warning.50"
            >
              <HStack align="center" spacing={2.5} minW={0}>
                <Icon
                  as={FiAlertTriangle}
                  color="warning.700"
                  boxSize={4}
                  flexShrink={0}
                />
                <Text fontSize="xs" color="warning.900" lineHeight="1.5">
                  <Text as="span" fontWeight="700">
                    {missingModuleNames.length} 个模块尚未配置模型：
                  </Text>
                  {missingModuleNames.join("、")}
                  （仅表示配置就绪度，不代表实时在线状态）。
                </Text>
              </HStack>
              <Link
                as={NextLink}
                href="/system/llm-config"
                fontSize="xs"
                fontWeight="700"
                color="warning.800"
                whiteSpace="nowrap"
                _hover={{ color: "warning.900", textDecoration: "underline" }}
              >
                前往配置 →
              </Link>
            </Flex>
          )}

          {llmStatusError && (
            <Flex align="center" gap={3} color="error.700" px={1}>
              <Text fontSize="xs">模型配置状态加载失败。</Text>
              <Button
                size="xs"
                variant="ghost"
                leftIcon={<FiRefreshCw />}
                onClick={() => refreshLLMStatus()}
              >
                重试
              </Button>
            </Flex>
          )}

          {statsError && (
            <Flex
              align="center"
              justify="space-between"
              px={4}
              py={2}
              borderRadius="10px"
              bg="error.50"
              border="1px solid"
              borderColor="error.200"
              color="error.700"
            >
              <Text fontSize="xs">模块统计数据加载失败，请重试。</Text>
              <Button
                size="xs"
                variant="outline"
                borderColor="error.300"
                color="error.700"
                leftIcon={<FiRefreshCw />}
                onClick={() => refreshStats()}
              >
                重新加载
              </Button>
            </Flex>
          )}

          {/* 2. 紧凑 6 模块业务链路条 */}
          <ModulePipeline
            modules={statsData?.modules}
            intelStat={statsData?.tender_intel}
            period={period}
            loading={statsLoading}
            failed={Boolean(statsError)}
          />

          {/* 3. 非对称 Bento 驾驶舱主体：左栏近期工作推进清单 + 右栏个人使用监控 */}
          <Grid
            templateColumns={{
              base: "minmax(0, 1fr)",
              xl: "minmax(0, 1.45fr) minmax(340px, 1fr)",
            }}
            gap={{ base: 4, md: 5 }}
            alignItems="start"
          >
            <WorkstreamPanel
              items={recentItems}
              counts={recentCounts}
              statusFilter={workStatus}
              moduleFilter={workModule}
              onStatusChange={setWorkStatus}
              onModuleChange={setWorkModule}
              loading={recentLoading}
              error={recentError}
              onRetry={() => refreshRecent()}
            />

            <Box minW={0}>
              <UsageTelemetry
                period={period}
                trendDays={trendDays}
                onTrendDaysChange={setTrendDays}
                data={telemetryData}
                loading={telemetryLoading}
                error={telemetryError}
                onRetry={() => refreshTelemetry()}
              />
            </Box>
          </Grid>
        </VStack>
      </PageContent>
    </PageViewport>
  );
}
