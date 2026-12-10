"use client";

/* Hallmark · macrostructure: Workbench · genre: modern-minimal · theme: BidEngine deep-sea/gold (preserved tokens)
 * audience: 专业售前人员 · use: 全局评标/问标工作台，集中查看会话历史、核查企业素材与维护长期投标红线 · tone: technical, restrained
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V5
 */
import React, { useCallback, useEffect, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Flex,
  Grid,
  GridItem,
  HStack,
  IconButton,
  Skeleton,
  Stack,
  Text,
  useToast,
} from "@chakra-ui/react";
import { FiMessageSquare, FiPlus, FiTrash2 } from "react-icons/fi";

import { BidAskPanel } from "@/components/bid-ask/bid-ask-panel";
import {
  DataSurface,
  WorkspaceShell,
} from "@/components/analysis/bid-analysis-v3/workspace";
import { PageViewport } from "@/components/layout/responsive-page";
import {
  deleteAskSession,
  listAskSessions,
  type AskScopeType,
  type AskSessionItem,
} from "@/service/bid-ask";

const SCOPE_META: Record<AskScopeType, { label: string; scheme: string }> = {
  intel: { label: "情报评标", scheme: "blue" },
  analysis: { label: "解析问标", scheme: "green" },
  global: { label: "全局评标", scheme: "yellow" },
};

function formatTime(unixSec: number) {
  if (!unixSec) return "";
  const d = new Date(unixSec * 1000);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getMonth() + 1}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export default function BidAskGlobalPage() {
  const toast = useToast();
  const [sessions, setSessions] = useState<AskSessionItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [selectedSession, setSelectedSession] = useState<AskSessionItem | null>(
    null,
  );
  const [scopeFilter, setScopeFilter] = useState<"" | AskScopeType>("");
  const [pendingSessionId, setPendingSessionId] = useState<string>("");

  // 承接首页驾驶舱深链（如 /bid-ask?session=<id> 直接续聊）
  useEffect(() => {
    if (typeof window === "undefined") return;
    const sid = new URLSearchParams(window.location.search).get("session");
    if (sid) setPendingSessionId(sid);
  }, []);

  const loadSessions = useCallback(async () => {
    setLoading(true);
    try {
      const list = await listAskSessions({
        scope_type: scopeFilter || undefined,
        limit: 50,
      });
      setSessions(list);
    } catch {
      // 忽略首次加载错误
    } finally {
      setLoading(false);
    }
  }, [scopeFilter]);

  useEffect(() => {
    loadSessions();
  }, [loadSessions]);

  useEffect(() => {
    if (!pendingSessionId || loading) return;
    const match = sessions.find((s) => s.session_id === pendingSessionId);
    if (match) {
      setSelectedSession(match);
    }
    setPendingSessionId("");
  }, [pendingSessionId, loading, sessions]);

  const handleDelete = async (sid: string, e: React.MouseEvent) => {
    e.stopPropagation();
    try {
      await deleteAskSession(sid);
      setSessions((prev) => prev.filter((s) => s.session_id !== sid));
      if (selectedSession?.session_id === sid) {
        setSelectedSession(null);
      }
      toast({ status: "info", title: "会话已删除" });
    } catch (err: any) {
      toast({
        status: "error",
        title: "删除失败",
        description: err?.response?.data?.message || err?.message || "请稍后重试",
      });
    }
  };

  const activeScopeType: AskScopeType = selectedSession?.scope_type || "global";
  const activeScopeId = selectedSession?.scope_id || 0;

  return (
    <PageViewport>
      <WorkspaceShell
        maxWidth="none"
        h={{ base: "auto", lg: "100dvh" }}
        minH={{ base: "100%", lg: 0 }}
        p={{ base: 3, md: 5 }}
        contentProps={{ h: { base: "auto", lg: "full" }, minH: 0 }}
      >
        <Flex direction="column" h="100%" minH={0} gap={4}>
          <Flex
            justify="space-between"
            align={{ base: "flex-start", md: "center" }}
            direction={{ base: "column", md: "row" }}
            gap={2}
          >
            <Box>
              <Text
                as="h1"
                fontSize={{ base: "xl", md: "2xl" }}
                fontWeight="800"
                color="workbench.text"
                lineHeight="1.25"
              >
                评标 / 问标
              </Text>
              <Text mt={1} fontSize="sm" color="workbench.muted">
                标前 Go/No-Go 可行性评估、企业资质与业绩储备盘点、跨项目长期投标红线记忆
              </Text>
            </Box>
            <Button
              minH="44px"
              px={4}
              bg="workbench.control"
              color="white"
              leftIcon={<FiPlus aria-hidden />}
              onClick={() => setSelectedSession(null)}
              _hover={{ bg: "primary.700" }}
            >
              新建全局评标对话
            </Button>
          </Flex>

          <Grid
            flex={1}
            minH={{ base: "600px", lg: 0 }}
            templateColumns={{ base: "1fr", lg: "300px minmax(0, 1fr)" }}
            gap={4}
          >
            {/* 左侧会话历史栏 */}
            <GridItem minW={0} minH={0} h={{ base: "auto", lg: "100%" }}>
              <DataSurface
                h="100%"
                p={3.5}
                display="flex"
                flexDirection="column"
                overflow="hidden"
              >
                <HStack spacing={1.5} mb={3} wrap="wrap">
                  {(
                    [
                      { key: "", label: "全部" },
                      { key: "intel", label: "情报" },
                      { key: "analysis", label: "解析" },
                      { key: "global", label: "全局" },
                    ] as const
                  ).map((tab) => {
                    const active = scopeFilter === tab.key;
                    return (
                      <Button
                        key={tab.key || "all"}
                        size="xs"
                        minH="32px"
                        px={2.5}
                        borderRadius="8px"
                        bg={active ? "workbench.control" : "workbench.canvas"}
                        color={active ? "white" : "workbench.muted"}
                        onClick={() => setScopeFilter(tab.key)}
                        _hover={{
                          bg: active ? "workbench.control" : "primary.50",
                        }}
                      >
                        {tab.label}
                      </Button>
                    );
                  })}
                </HStack>

                <Box flex={1} minH={0} overflowY="auto" className="thin-scrollbars">
                  {loading ? (
                    <Stack spacing={2}>
                      {[0, 1, 2, 3].map((k) => (
                        <Skeleton key={k} height="62px" borderRadius="10px" />
                      ))}
                    </Stack>
                  ) : sessions.length === 0 ? (
                    <Flex
                      py={10}
                      px={3}
                      direction="column"
                      align="center"
                      textAlign="center"
                      color="workbench.muted"
                    >
                      <FiMessageSquare size={22} />
                      <Text mt={2} fontSize="xs" lineHeight="1.6">
                        暂无历史会话。可在右侧发起评标对话，或在情报详情页、招标解析详情页中随时唤起。
                      </Text>
                    </Flex>
                  ) : (
                    <Stack spacing={2}>
                      {sessions.map((item) => {
                        const isSelected =
                          selectedSession?.session_id === item.session_id;
                        const meta = SCOPE_META[item.scope_type] || {
                          label: "评标",
                          scheme: "gray",
                        };
                        return (
                          <Box
                            key={item.session_id}
                            role="button"
                            tabIndex={0}
                            p={3}
                            borderRadius="12px"
                            border="1px solid"
                            borderColor={
                              isSelected ? "primary.400" : "workbench.line"
                            }
                            bg={isSelected ? "primary.50" : "white"}
                            cursor="pointer"
                            onClick={() => setSelectedSession(item)}
                            onKeyDown={(e) => {
                              if (e.key === "Enter" || e.key === " ") {
                                e.preventDefault();
                                setSelectedSession(item);
                              }
                            }}
                            _hover={{ borderColor: "primary.300" }}
                          >
                            <Flex align="center" justify="space-between" gap={2}>
                              <Badge
                                colorScheme={meta.scheme}
                                variant="subtle"
                                fontSize="10px"
                                borderRadius="md"
                              >
                                {meta.label}
                              </Badge>
                              <HStack spacing={1}>
                                <Text
                                  fontSize="11px"
                                  color="workbench.muted"
                                  sx={{ fontVariantNumeric: "tabular-nums" }}
                                >
                                  {formatTime(item.update_time)}
                                </Text>
                                <IconButton
                                  aria-label="删除会话"
                                  icon={<FiTrash2 />}
                                  size="xs"
                                  variant="ghost"
                                  color="workbench.muted"
                                  onClick={(e) =>
                                    handleDelete(item.session_id, e)
                                  }
                                />
                              </HStack>
                            </Flex>
                            <Text
                              mt={1.5}
                              fontSize="xs"
                              fontWeight="600"
                              color="workbench.text"
                              noOfLines={2}
                              lineHeight="1.5"
                            >
                              {item.title || "未命名评标会话"}
                            </Text>
                          </Box>
                        );
                      })}
                    </Stack>
                  )}
                </Box>
              </DataSurface>
            </GridItem>

            {/* 右侧评标/问标主面板 */}
            <GridItem minW={0} minH={0} h={{ base: "680px", lg: "100%" }}>
              <BidAskPanel
                scopeType={activeScopeType}
                scopeId={activeScopeId}
                scopeTitle={selectedSession?.title || "全局评标与企业素材核查"}
                variant="page"
                externalSessionId={selectedSession?.session_id ?? null}
                onSessionChange={(sid) => {
                  if (!sid) {
                    setSelectedSession(null);
                  } else {
                    const found = sessions.find((s) => s.session_id === sid);
                    if (found) setSelectedSession(found);
                  }
                }}
                onSessionsUpdated={loadSessions}
              />
            </GridItem>
          </Grid>
        </Flex>
      </WorkspaceShell>
    </PageViewport>
  );
}
