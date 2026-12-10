"use client";

/* Hallmark · component: bid-ask-panel · genre: modern-minimal · theme: BidEngine deep-sea/gold (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · empty · error · streaming · interrupted
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V5
 */
import React, {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useRouter } from "next/navigation";
import {
  Badge,
  Box,
  Button,
  Divider,
  Flex,
  HStack,
  Icon,
  IconButton,
  Menu,
  MenuButton,
  MenuItem,
  MenuList,
  Spinner,
  Stack,
  Text,
  Textarea,
  Tooltip,
  Wrap,
  WrapItem,
  useDisclosure,
  useToast,
} from "@chakra-ui/react";
import {
  FiAlertTriangle,
  FiArrowRight,
  FiBookmark,
  FiCheckCircle,
  FiChevronDown,
  FiCompass,
  FiFileText,
  FiLayers,
  FiPlus,
  FiRefreshCw,
  FiSend,
  FiSliders,
  FiSquare,
  FiTrash2,
  FiX,
} from "react-icons/fi";

import { ActionConfirmCard } from "@/components/bid-ask/action-confirm-card";
import { AskMarkdownContent } from "@/components/bid-ask/ask-markdown";
import { MemoryManagerModal } from "@/components/bid-ask/memory-manager-modal";
import {
  deleteAskSession,
  getAskSessionMessages,
  listAskSessions,
  streamAskChat,
  streamAskResume,
  syncAnalysisTenderIndex,
  type AskCitation,
  type AskMessage,
  type AskMode,
  type AskPendingAction,
  type AskScopeType,
  type AskSessionItem,
} from "@/service/bid-ask";

interface ToolStepItem {
  key: string;
  tool: string;
  label: string;
  status: "running" | "done";
}

function normalizeStepLabel(rawMessage: string): string {
  let text = (rawMessage || "").trim();
  // 去掉末尾重复的“完成”“已完成”或省略号，由右侧彩色状态标签统一表达状态
  text = text.replace(/\s*(已完成|完成)\s*$/, "").replace(/[.。…]+$/, "").trim();
  // 去掉开头的“正在”，让步骤名更像清晰动词短语
  text = text.replace(/^正在/, "").trim();
  return text || "处理中";
}

const QUICK_PROMPTS: Record<
  AskScopeType,
  Array<{ label: string; prompt: string; mode: AskMode; primary?: boolean }>
> = {
  intel: [
    {
      label: "一键标前评标（Go/No-Go）",
      prompt:
        "请对我司参与本项目的可行性做一次完整的标前评标（Go/No-Go）：逐项核对公告中的资格条件、业绩要求、预算与风险，检索我司素材库中的资质（重点排查是否过期）和历史业绩（重点核对合同金额是否达标），并结合我的长期投标红线，输出“满足 / 风险 / 缺口”对照表与可投性结论建议。",
      mode: "go_nogo",
      primary: true,
    },
    {
      label: "核对资质有效期缺口",
      prompt:
        "请对照本公告的资质要求，核对我司素材库中的资质证书是否齐全、有没有已过期或即将到期的证书。",
      mode: "go_nogo",
    },
    {
      label: "核对业绩合同额匹配",
      prompt:
        "请对照本公告的业绩要求，检索我司历史业绩并逐条对比合同金额是否达标，列出具体差额。",
      mode: "go_nogo",
    },
    {
      label: "确认可投，转入招标解析",
      prompt:
        "我确认本项目具备投标条件，请帮我准备转入招标解析工作台的预填入口。",
      mode: "workspace_action",
    },
  ],
  analysis: [
    {
      label: "Go/No-Go 资格与业绩评审",
      prompt:
        "请基于当前招标解析文件与我司素材库，执行完整的标前 Go/No-Go 评审：核对硬性资格门槛、废标项、业绩合同额要求、资质有效期（标记已过期证书）以及我的拒投红线，输出结构化对照表与结论建议。",
      mode: "go_nogo",
      primary: true,
    },
    {
      label: "付款节点与垫资风险",
      prompt:
        "这份招标书的付款节点、质保金和验收条件是怎么约定的？是否存在高垫资风险？请标出原文页码。",
      mode: "doc_qa",
    },
    {
      label: "评分标准与扣分红线",
      prompt:
        "请读取评分标准原表，总结技术分、商务分和价格分的权重，并列出容易丢分或废标的关键条款及页码。",
      mode: "doc_qa",
    },
    {
      label: "将核心风险加入关注",
      prompt:
        "请把本项目最需要商务确认的一条核心风险条款，添加到“我的关注”列表中。",
      mode: "workspace_action",
    },
    {
      label: "按蓝图创建标书项目",
      prompt:
        "我已经核对完招标解析结果，请按当前标书蓝图帮我一键创建投标文件生成项目。",
      mode: "workspace_action",
    },
  ],
  global: [
    {
      label: "盘点资质库与过期预警",
      prompt:
        "请盘点我司素材库中的全部企业资质证书，标出哪些有效、哪些已过期或即将到期。",
      mode: "go_nogo",
      primary: true,
    },
    {
      label: "查看高金额代表业绩",
      prompt:
        "请检索我司素材库中的历史业绩，按合同金额与行业领域梳理可用于投标的核心代表业绩。",
      mode: "go_nogo",
    },
    {
      label: "设定一条拒投红线",
      prompt:
        "请记住我的长期投标红线：以后预算低于 50 万元或垫资比例超过 30% 的项目，评标时直接预警提示谨慎放弃。",
      mode: "doc_qa",
    },
  ],
};

function extractInternalLinks(
  text: string,
): Array<{ url: string; label: string }> {
  const links: Array<{ url: string; label: string }> = [];
  const seen = new Set<string>();
  const analysisMatch = text.match(/\/bid-analysis\?[^\s）)】]+/g);
  if (analysisMatch) {
    for (const url of analysisMatch) {
      if (!seen.has(url)) {
        seen.add(url);
        links.push({ url, label: "前往上传招标文件并启动解析" });
      }
    }
  }
  const bidGenMatch = text.match(/\/file-gen\/\d+/g);
  if (bidGenMatch) {
    for (const url of bidGenMatch) {
      if (!seen.has(url)) {
        seen.add(url);
        links.push({ url, label: "前往标书生成工作台" });
      }
    }
  }
  return links;
}

export interface BidAskPanelProps {
  scopeType: AskScopeType;
  scopeId?: number;
  scopeTitle?: string;
  variant?: "embedded" | "drawer" | "page";
  /** 抽屉模式下的关闭回调，内置到顶栏右侧，避免与操作按钮重叠 */
  onClose?: () => void;
  /** 受控会话 ID（用于全局工作台左侧切换会话） */
  externalSessionId?: string | null;
  onSessionChange?: (_sessionId: string | null) => void;
  onSessionsUpdated?: () => void;
  /** 招标解析页点击 [P.x] 时联动左侧 PDF 跳页 */
  onJumpPage?: (_pageNo: number, _citation: AskCitation) => void;
  /** 写操作执行完成后回调（如刷新解析页关注列表） */
  onActionCompleted?: (_toolName?: string) => void;
}

export function BidAskPanel({
  scopeType,
  scopeId = 0,
  scopeTitle,
  variant = "embedded",
  onClose,
  externalSessionId,
  onSessionChange,
  onSessionsUpdated,
  onJumpPage,
  onActionCompleted,
}: BidAskPanelProps) {
  const router = useRouter();
  const toast = useToast();
  const memoryModal = useDisclosure();

  const [sessions, setSessions] = useState<AskSessionItem[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string | null>(
    externalSessionId ?? null,
  );
  const [messages, setMessages] = useState<AskMessage[]>([]);
  const [pendingAction, setPendingAction] = useState<AskPendingAction | null>(
    null,
  );
  const [loadingHistory, setLoadingHistory] = useState(false);
  const [streaming, setStreaming] = useState(false);
  const [resuming, setResuming] = useState(false);
  const [syncingIndex, setSyncingIndex] = useState(false);
  const [toolSteps, setToolSteps] = useState<ToolStepItem[]>([]);
  const [input, setInput] = useState("");

  const abortRef = useRef<AbortController | null>(null);
  const scrollEndRef = useRef<HTMLDivElement | null>(null);
  const activeSessionRef = useRef<string | null>(activeSessionId);

  useEffect(() => {
    activeSessionRef.current = activeSessionId;
  }, [activeSessionId]);

  const scrollToBottom = useCallback(() => {
    window.requestAnimationFrame(() => {
      scrollEndRef.current?.scrollIntoView({ behavior: "smooth", block: "end" });
    });
  }, []);

  const recordToolStep = useCallback(
    (tool: string, rawStatus: string, rawMessage: string) => {
      const label = normalizeStepLabel(rawMessage);
      const status: "running" | "done" =
        rawStatus === "done" || /完成$/.test((rawMessage || "").trim())
          ? "done"
          : "running";

      setToolSteps((prev) => {
        // 如果之前有初始化占位步骤，收到真实工具步骤时替换掉
        const base =
          tool !== "__init__"
            ? prev.filter((item) => item.tool !== "__init__")
            : prev;

        // 从尾部查找同 tool 的 running 步骤，原地更新为 done（避免“同步索引”等步骤出现两条）
        for (let i = base.length - 1; i >= 0; i -= 1) {
          if (
            base[i].tool === tool &&
            (base[i].status === "running" || base[i].label === label)
          ) {
            const next = [...base];
            next[i] = {
              ...next[i],
              label:
                status === "done" && tool === "index_sync"
                  ? label
                  : next[i].status === "running" && label
                    ? label
                    : next[i].label,
              status,
            };
            return next;
          }
        }

        // 若新步骤开始，先将之前遗留的 running 态步骤收口为 done
        const settled = base.map((item) =>
          item.status === "running" && status === "running"
            ? { ...item, status: "done" as const }
            : item,
        );
        return [
          ...settled,
          {
            key: `${tool}_${settled.length}_${Date.now()}`,
            tool,
            label,
            status,
          },
        ].slice(-8);
      });
    },
    [],
  );

  const loadSessionHistory = useCallback(
    async (sid: string) => {
      setLoadingHistory(true);
      setToolSteps([]);
      try {
        const data = await getAskSessionMessages(sid);
        setMessages(data?.messages || []);
        setPendingAction(data?.pending_action || null);
      } catch (err: any) {
        toast({
          status: "error",
          title: "加载会话历史失败",
          description:
            err?.response?.data?.message || err?.message || "请稍后重试",
        });
      } finally {
        setLoadingHistory(false);
      }
    },
    [toast],
  );

  const refreshSessions = useCallback(
    async (autoSelectLatest = false) => {
      try {
        const list = await listAskSessions({
          scope_type: scopeType,
          scope_id: scopeId > 0 ? scopeId : undefined,
          limit: 30,
        });
        setSessions(list);
        if (autoSelectLatest && list.length > 0 && !activeSessionRef.current) {
          const latest = list[0].session_id;
          setActiveSessionId(latest);
          onSessionChange?.(latest);
          await loadSessionHistory(latest);
        }
      } catch {
        // 静默容错，不影响新发起会话
      }
    },
    [scopeType, scopeId, onSessionChange, loadSessionHistory],
  );

  // 初始化按 scope 拉取历史会话（刷新页面后自动恢复最近一条，包括挂起中的操作确认卡片）
  useEffect(() => {
    if (externalSessionId !== undefined) return;
    setActiveSessionId(null);
    setMessages([]);
    setPendingAction(null);
    setToolSteps([]);
    refreshSessions(true);
  }, [scopeType, scopeId, externalSessionId, refreshSessions]);

  // 外部受控会话切换（如全局 /bid-ask 左侧会话列表）
  useEffect(() => {
    if (externalSessionId === undefined) return;
    if (externalSessionId === activeSessionRef.current) return;
    setActiveSessionId(externalSessionId);
    if (!externalSessionId) {
      setMessages([]);
      setPendingAction(null);
      setToolSteps([]);
    } else {
      loadSessionHistory(externalSessionId);
    }
  }, [externalSessionId, loadSessionHistory]);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  const handleNewSession = () => {
    abortRef.current?.abort();
    setStreaming(false);
    setResuming(false);
    setActiveSessionId(null);
    onSessionChange?.(null);
    setMessages([]);
    setPendingAction(null);
    setToolSteps([]);
  };

  const handleSelectSession = async (sid: string) => {
    if (streaming) return;
    setActiveSessionId(sid);
    onSessionChange?.(sid);
    await loadSessionHistory(sid);
  };

  const handleDeleteSession = async (sid: string, e?: React.MouseEvent) => {
    e?.stopPropagation();
    try {
      await deleteAskSession(sid);
      setSessions((prev) => prev.filter((s) => s.session_id !== sid));
      if (activeSessionId === sid) {
        handleNewSession();
      }
      onSessionsUpdated?.();
      toast({ status: "info", title: "会话已删除" });
    } catch (err: any) {
      toast({
        status: "error",
        title: "删除会话失败",
        description:
          err?.response?.data?.message || err?.message || "请稍后重试",
      });
    }
  };

  const handleSyncIndex = async () => {
    if (scopeType !== "analysis" || scopeId <= 0) return;
    setSyncingIndex(true);
    try {
      const res = await syncAnalysisTenderIndex(scopeId);
      toast({
        status: "success",
        title: "招标书检索索引已同步",
        description: `共索引 ${res?.upserted ?? 0} 个文档块与条款（向量化 ${res?.embedded ?? 0} 条）`,
      });
    } catch (err: any) {
      toast({
        status: "error",
        title: "同步索引失败",
        description: err?.response?.data?.msg || err?.message || "请稍后重试",
      });
    } finally {
      setSyncingIndex(false);
    }
  };

  const upsertAssistantMessage = useCallback(
    (
      assistantMsgId: string,
      updater: (_prev: AskMessage | null) => AskMessage,
    ) => {
      setMessages((prev) => {
        const idx = prev.findIndex((m) => m.id === assistantMsgId);
        if (idx === -1) {
          return [...prev, updater(null)];
        }
        const next = [...prev];
        next[idx] = updater(next[idx]);
        return next;
      });
    },
    [],
  );

  const sendMessage = useCallback(
    async (text: string, mode: AskMode = "auto") => {
      const clean = text.trim();
      if (!clean || streaming || resuming) return;
      if (pendingAction) {
        toast({
          status: "warning",
          title: "请先处理当前待确认的操作卡片",
          description: "您可以点击“确认执行”或“取消”后再继续提问。",
        });
        return;
      }

      const userMsgId = `u_${Date.now()}`;
      const assistantMsgId = `a_${Date.now() + 1}`;
      setMessages((prev) => [
        ...prev,
        { id: userMsgId, role: "user", content: clean },
      ]);
      setInput("");
      setStreaming(true);
      setToolSteps([
        {
          key: "__init__",
          tool: "__init__",
          label: "理解问题并规划检索路径",
          status: "running",
        },
      ]);
      scrollToBottom();

      const controller = new AbortController();
      abortRef.current = controller;

      try {
        await streamAskChat(
          {
            session_id: activeSessionRef.current || undefined,
            scope_type: scopeType,
            scope_id: scopeId,
            message: clean,
            mode,
          },
          {
            onSession: (sess) => {
              setActiveSessionId(sess.session_id);
              activeSessionRef.current = sess.session_id;
              onSessionChange?.(sess.session_id);
              onSessionsUpdated?.();
              refreshSessions(false);
            },
            onToolStatus: (st) => {
              recordToolStep(
                st.tool || "tool",
                st.status || "running",
                st.message || "",
              );
              scrollToBottom();
            },
            onToken: (delta) => {
              setToolSteps((prev) =>
                prev.map((item) =>
                  item.status === "running"
                    ? { ...item, status: "done" }
                    : item,
                ),
              );
              upsertAssistantMessage(assistantMsgId, (cur) => ({
                id: assistantMsgId,
                role: "assistant",
                content: (cur?.content || "") + delta,
                citations: cur?.citations || [],
              }));
              scrollToBottom();
            },
            onCitations: (data) => {
              upsertAssistantMessage(assistantMsgId, (cur) => {
                const nextContent =
                  data.changed && typeof data.cleaned_answer === "string"
                    ? data.cleaned_answer
                    : cur?.content || "";
                return {
                  id: assistantMsgId,
                  role: "assistant",
                  content: nextContent,
                  citations: data.citations || [],
                };
              });
            },
            onActionRequired: (pending) => {
              setPendingAction(pending);
              setToolSteps([]);
              scrollToBottom();
            },
            onMemorySaved: (mem) => {
              toast({
                status: "success",
                title: "已记住长期投标偏好",
                description: `${mem.category_label}：${mem.content}`,
                duration: 4000,
                isClosable: true,
              });
            },
            onDone: (data) => {
              setToolSteps([]);
              if (!data.interrupted && data.answer) {
                upsertAssistantMessage(assistantMsgId, (cur) => ({
                  id: assistantMsgId,
                  role: "assistant",
                  content: cur?.content?.trim() ? cur.content : data.answer || "",
                  citations: cur?.citations?.length
                    ? cur.citations
                    : data.citations || [],
                }));
              }
              refreshSessions(false);
              onSessionsUpdated?.();
            },
            onError: (errMsg) => {
              setToolSteps([]);
              upsertAssistantMessage(assistantMsgId, (cur) => ({
                id: assistantMsgId,
                role: "assistant",
                content: cur?.content?.trim()
                  ? cur.content
                  : `请求未能完成：${errMsg}`,
                citations: cur?.citations || [],
              }));
              toast({
                status: "error",
                title: "评标 / 问标请求失败",
                description: errMsg,
                duration: 5000,
                isClosable: true,
              });
            },
          },
          controller.signal,
        );
      } catch (err: any) {
        if (err?.name !== "AbortError") {
          toast({
            status: "error",
            title: "连接中断",
            description: err?.message || "请检查网络或服务状态后重试",
          });
        }
      } finally {
        setStreaming(false);
        setToolSteps([]);
        abortRef.current = null;
      }
    },
    [
      streaming,
      resuming,
      pendingAction,
      scopeType,
      scopeId,
      scrollToBottom,
      recordToolStep,
      upsertAssistantMessage,
      onSessionChange,
      onSessionsUpdated,
      refreshSessions,
      toast,
    ],
  );

  const handleResumeAction = async (
    approved: boolean,
    editedArgs?: Record<string, any>,
  ) => {
    const sid = activeSessionRef.current;
    const currentTool = pendingAction?.tool_name;
    if (!sid || resuming || streaming) return;

    const assistantMsgId = `a_resume_${Date.now()}`;
    setResuming(true);
    setToolSteps([
      {
        key: "resume_exec",
        tool: currentTool || "resume",
        label: approved ? "执行已确认的工作台操作" : "取消该操作",
        status: "running",
      },
    ]);
    scrollToBottom();

    const controller = new AbortController();
    abortRef.current = controller;

    try {
      await streamAskResume(
        {
          session_id: sid,
          approved,
          edited_args: editedArgs,
        },
        {
          onToolStatus: (st) => {
            recordToolStep(
              st.tool || "resume",
              st.status || "running",
              st.message || "",
            );
            scrollToBottom();
          },
          onToken: (delta) => {
            setToolSteps((prev) =>
              prev.map((item) =>
                item.status === "running"
                  ? { ...item, status: "done" }
                  : item,
              ),
            );
            upsertAssistantMessage(assistantMsgId, (cur) => ({
              id: assistantMsgId,
              role: "assistant",
              content: (cur?.content || "") + delta,
              citations: cur?.citations || [],
            }));
            scrollToBottom();
          },
          onCitations: (data) => {
            upsertAssistantMessage(assistantMsgId, (cur) => {
              const nextContent =
                data.changed && typeof data.cleaned_answer === "string"
                  ? data.cleaned_answer
                  : cur?.content || "";
              return {
                id: assistantMsgId,
                role: "assistant",
                content: nextContent,
                citations: data.citations || [],
              };
            });
          },
          onDone: (data) => {
            setPendingAction(null);
            setToolSteps([]);
            if (data.answer) {
              upsertAssistantMessage(assistantMsgId, (cur) => ({
                id: assistantMsgId,
                role: "assistant",
                content: cur?.content?.trim() ? cur.content : data.answer || "",
                citations: cur?.citations || [],
              }));
            }
            if (approved) {
              onActionCompleted?.(currentTool);
            }
          },
          onError: (errMsg) => {
            setToolSteps([]);
            toast({
              status: "error",
              title: "操作执行失败",
              description: errMsg,
              duration: 5000,
              isClosable: true,
            });
          },
        },
        controller.signal,
      );
    } finally {
      setResuming(false);
      setToolSteps([]);
      abortRef.current = null;
    }
  };

  const quickPrompts = useMemo(
    () => QUICK_PROMPTS[scopeType] || [],
    [scopeType],
  );
  const activeSessionObj = sessions.find(
    (s) => s.session_id === activeSessionId,
  );
  const isCompactEmbedded = variant === "embedded";

  return (
    <Flex
      direction="column"
      h={variant === "embedded" ? "auto" : "100%"}
      minH={variant === "embedded" ? "440px" : 0}
      maxH={variant === "embedded" ? "760px" : "100%"}
      bg="white"
      borderRadius={variant === "drawer" ? "0" : "14px"}
      border={variant === "drawer" ? "none" : "1px solid"}
      borderColor="workbench.line"
      overflow="hidden"
    >
      {/* 顶部控制栏：抽屉模式下将关闭按钮直接编排在右端，杜绝绝对定位遮挡 */}
      <Flex
        px={{ base: 3.5, md: 5 }}
        py={3}
        borderBottom="1px solid"
        borderColor="workbench.line"
        bg="workbench.canvas"
        align="center"
        justify="space-between"
        gap={3}
        wrap="wrap"
      >
        <HStack spacing={2.5} minW={0} flex="1 1 220px">
          <Flex
            w="34px"
            h="34px"
            borderRadius="10px"
            bg="workbench.control"
            color="gold.300"
            align="center"
            justify="center"
            flexShrink={0}
          >
            <Icon as={FiCompass} boxSize={4} />
          </Flex>
          <Box minW={0} flex={1}>
            <HStack spacing={2} wrap="wrap">
              <Text fontWeight="780" fontSize="sm" color="workbench.text">
                {scopeType === "intel"
                  ? "标前评标与问标副驾驶"
                  : scopeType === "analysis"
                    ? "招标文档问标与评标助手"
                    : "评标 / 问标工作台"}
              </Text>
              <Badge
                bg="gold.50"
                color="gold.800"
                border="1px solid"
                borderColor="gold.200"
                borderRadius="full"
                px={2}
                fontSize="10px"
                textTransform="none"
              >
                Go/No-Go · 溯源核验
              </Badge>
            </HStack>
            {scopeTitle && (
              <Text fontSize="xs" color="workbench.muted" noOfLines={1}>
                {scopeTitle}
              </Text>
            )}
          </Box>
        </HStack>

        <HStack spacing={1.5} wrap="wrap" justify="flex-end" flexShrink={0}>
          {variant !== "page" && sessions.length > 0 && (
            <Menu>
              <MenuButton
                as={Button}
                size="xs"
                minH="36px"
                variant="outline"
                bg="white"
                borderColor="neutral.200"
                rightIcon={<FiChevronDown />}
                maxW="170px"
              >
                <Text noOfLines={1} fontSize="xs">
                  {activeSessionObj?.title || `历史会话 (${sessions.length})`}
                </Text>
              </MenuButton>
              <MenuList maxW="300px" maxH="280px" overflowY="auto" zIndex={30}>
                {sessions.map((s) => (
                  <MenuItem
                    key={s.session_id}
                    onClick={() => handleSelectSession(s.session_id)}
                    bg={
                      s.session_id === activeSessionId
                        ? "primary.50"
                        : undefined
                    }
                  >
                    <Flex w="full" align="center" justify="space-between" gap={2}>
                      <Text fontSize="xs" noOfLines={1} flex={1}>
                        {s.title || "未命名会话"}
                      </Text>
                      <IconButton
                        aria-label="删除会话"
                        icon={<FiTrash2 />}
                        size="xs"
                        variant="ghost"
                        color="workbench.muted"
                        onClick={(e) => handleDeleteSession(s.session_id, e)}
                      />
                    </Flex>
                  </MenuItem>
                ))}
              </MenuList>
            </Menu>
          )}

          {scopeType === "analysis" && scopeId > 0 && (
            <Tooltip label="将当前招标书文档块、条款与风险重新同步到向量检索库">
              <Button
                size="xs"
                minH="36px"
                variant="outline"
                bg="white"
                borderColor="neutral.200"
                leftIcon={<FiRefreshCw aria-hidden />}
                isLoading={syncingIndex}
                onClick={handleSyncIndex}
              >
                同步索引
              </Button>
            </Tooltip>
          )}

          <Tooltip label="查看与管理跨会话生效的公司/个人拒投红线与偏好">
            <Button
              size="xs"
              minH="36px"
              variant="outline"
              bg="white"
              borderColor="neutral.200"
              leftIcon={<FiSliders aria-hidden />}
              onClick={memoryModal.onOpen}
            >
              投标红线
            </Button>
          </Tooltip>

          <Button
            size="xs"
            minH="36px"
            variant="outline"
            bg="white"
            borderColor="neutral.200"
            leftIcon={<FiPlus aria-hidden />}
            isDisabled={streaming || resuming}
            onClick={handleNewSession}
          >
            新对话
          </Button>

          {variant === "drawer" && onClose && (
            <>
              <Box
                w="1px"
                h="20px"
                bg="neutral.200"
                mx={0.5}
                flexShrink={0}
                aria-hidden
              />
              <Tooltip label="关闭问标抽屉">
                <IconButton
                  aria-label="关闭问标抽屉"
                  icon={<FiX />}
                  size="sm"
                  minW="36px"
                  minH="36px"
                  variant="ghost"
                  color="workbench.muted"
                  onClick={onClose}
                  _hover={{ bg: "neutral.100", color: "workbench.text" }}
                  _focusVisible={{
                    boxShadow: "0 0 0 2px var(--chakra-colors-gold-400)",
                  }}
                />
              </Tooltip>
            </>
          )}
        </HStack>
      </Flex>

      {/* 对话流区域 */}
      <Box
        flex={1}
        minH={isCompactEmbedded ? "240px" : 0}
        overflowY="auto"
        px={{ base: 3.5, md: 5 }}
        py={4}
        className="thin-scrollbars"
      >
        {loadingHistory ? (
          <Flex
            py={10}
            justify="center"
            align="center"
            gap={2.5}
            color="workbench.muted"
          >
            <Spinner size="sm" color="primary.500" />
            <Text fontSize="sm">正在恢复对话历史与操作状态...</Text>
          </Flex>
        ) : messages.length === 0 && !pendingAction && toolSteps.length === 0 ? (
          <Stack spacing={4} py={2}>
            <Box
              p={4}
              borderRadius="12px"
              bg="workbench.canvas"
              border="1px solid"
              borderColor="workbench.line"
            >
              <Text fontWeight="700" fontSize="sm" color="workbench.text" mb={1}>
                {scopeType === "intel"
                  ? "先评标，再决策是否发起招标解析"
                  : scopeType === "analysis"
                    ? "针对整份招标书自由追问，回答附带原文页码与素材核验"
                    : "跨项目核查企业资质与业绩储备，设定您的拒投红线"}
              </Text>
              <Text fontSize="xs" color="workbench.muted" lineHeight="1.7">
                {scopeType === "intel"
                  ? "点击下方“一键标前评标”，AI 将自动读取本公告正文、检索素材库中的企业资质（排查是否过期）与历史业绩（对比合同金额），输出结构化 Go/No-Go 评估对照表。"
                  : scopeType === "analysis"
                    ? "支持长尾参数/跨页条款精准定位、读取完整二维评分表、核对企业素材缺口，也可直接添加关注点或按蓝图创建标书（写操作前均由您二次确认）。"
                    : "这里沉淀您的长期投标偏好与拒投红线（如“垫资超过 30% 不投”），并随时盘点企业资质与代表业绩。"}
              </Text>
            </Box>

            <Wrap spacing={2.5}>
              {quickPrompts.map((item) => (
                <WrapItem key={item.label}>
                  <Button
                    size="sm"
                    minH="44px"
                    px={4}
                    borderRadius="10px"
                    bg={item.primary ? "workbench.control" : "white"}
                    color={item.primary ? "white" : "workbench.text"}
                    border="1px solid"
                    borderColor={
                      item.primary ? "workbench.control" : "neutral.200"
                    }
                    fontWeight={item.primary ? "700" : "500"}
                    isDisabled={streaming || resuming}
                    onClick={() => sendMessage(item.prompt, item.mode)}
                    _hover={
                      item.primary
                        ? { bg: "primary.700", transform: "translateY(-1px)" }
                        : { borderColor: "primary.400", bg: "primary.50" }
                    }
                    _active={{ transform: "scale(0.98)" }}
                    _focusVisible={{
                      boxShadow: "0 0 0 2px var(--chakra-colors-gold-400)",
                    }}
                  >
                    {item.label}
                  </Button>
                </WrapItem>
              ))}
            </Wrap>
          </Stack>
        ) : (
          <Stack spacing={4}>
            {messages.map((msg) => {
              const isUser = msg.role === "user";
              const internalLinks = !isUser
                ? extractInternalLinks(msg.content)
                : [];
              return (
                <Flex
                  key={msg.id}
                  justify={isUser ? "flex-end" : "flex-start"}
                >
                  <Box
                    maxW={isUser ? "86%" : "100%"}
                    w={isUser ? "auto" : "full"}
                    px={4}
                    py={3.5}
                    borderRadius="14px"
                    bg={isUser ? "workbench.control" : "workbench.canvas"}
                    color={isUser ? "white" : "workbench.text"}
                    border={isUser ? "none" : "1px solid"}
                    borderColor="workbench.line"
                  >
                    {isUser ? (
                      <Text
                        fontSize="sm"
                        lineHeight="1.7"
                        whiteSpace="pre-wrap"
                        overflowWrap="anywhere"
                      >
                        {msg.content}
                      </Text>
                    ) : (
                      <Box>
                        <AskMarkdownContent content={msg.content} />

                        {internalLinks.length > 0 && (
                          <HStack spacing={2} mt={3} wrap="wrap">
                            {internalLinks.map((lnk) => (
                              <Button
                                key={lnk.url}
                                size="sm"
                                minH="40px"
                                bg="workbench.control"
                                color="white"
                                rightIcon={<FiArrowRight aria-hidden />}
                                onClick={() => router.push(lnk.url)}
                                _hover={{ bg: "primary.700" }}
                              >
                                {lnk.label}
                              </Button>
                            ))}
                          </HStack>
                        )}

                        {msg.citations && msg.citations.length > 0 && (
                          <>
                            <Divider my={3} borderColor="neutral.200" />
                            <Box>
                              <Text
                                fontSize="11px"
                                fontWeight="600"
                                color="workbench.muted"
                                mb={2}
                              >
                                溯源依据（点击页码定位原文）
                              </Text>
                              <Wrap spacing={2}>
                                {msg.citations.map((cit, idx) => {
                                  const isMat =
                                    cit.source_type === "company_material";
                                  const isExpired = Boolean(cit.meta?.expired);
                                  const hasPage =
                                    typeof cit.page_no === "number" &&
                                    cit.page_no > 0;
                                  const clickable =
                                    hasPage && Boolean(onJumpPage);

                                  return (
                                    <WrapItem key={`${cit.ref_id}_${idx}`}>
                                      <Tooltip
                                        label={
                                          cit.snippet
                                            ? `${cit.title}：${cit.snippet}`
                                            : cit.title
                                        }
                                        placement="top"
                                        hasArrow
                                      >
                                        <Button
                                          size="xs"
                                          minH="30px"
                                          px={2.5}
                                          variant="outline"
                                          bg="white"
                                          borderColor={
                                            isExpired
                                              ? "error.300"
                                              : isMat
                                                ? "gold.300"
                                                : "primary.200"
                                          }
                                          color={
                                            isExpired
                                              ? "error.700"
                                              : isMat
                                                ? "gold.800"
                                                : "primary.700"
                                          }
                                          cursor={
                                            clickable ? "pointer" : "default"
                                          }
                                          leftIcon={
                                            <Icon
                                              as={
                                                isExpired
                                                  ? FiAlertTriangle
                                                  : isMat
                                                    ? FiLayers
                                                    : cit.source_type ===
                                                        "intel_notice"
                                                      ? FiBookmark
                                                      : FiFileText
                                              }
                                              boxSize={3}
                                            />
                                          }
                                          onClick={() => {
                                            if (clickable && cit.page_no) {
                                              onJumpPage?.(cit.page_no, cit);
                                            }
                                          }}
                                          _hover={
                                            clickable
                                              ? {
                                                  bg: "primary.50",
                                                  borderColor: "primary.400",
                                                }
                                              : undefined
                                          }
                                        >
                                          {hasPage
                                            ? `P.${cit.page_no} · ${cit.title.slice(0, 14)}`
                                            : isMat
                                              ? `素材：${cit.title.slice(0, 18)}${isExpired ? "（已过期）" : ""}`
                                              : cit.title.slice(0, 18)}
                                        </Button>
                                      </Tooltip>
                                    </WrapItem>
                                  );
                                })}
                              </Wrap>
                            </Box>
                          </>
                        )}
                      </Box>
                    )}
                  </Box>
                </Flex>
              );
            })}

            {/* 唯一 SSE 执行步骤卡片：加粗步骤名 + 区分执行中（蓝）/ 已完成（绿）状态标签 */}
            {(streaming || resuming) && toolSteps.length > 0 && (
              <Box
                px={3.5}
                py={3}
                borderRadius="12px"
                bg="workbench.canvas"
                border="1px solid"
                borderColor="primary.100"
              >
                <Stack spacing={2}>
                  {toolSteps.map((step) => {
                    const isDone = step.status === "done";
                    return (
                      <Flex
                        key={step.key}
                        align="center"
                        justify="space-between"
                        gap={3}
                      >
                        <HStack spacing={2.5} minW={0} flex={1}>
                          {isDone ? (
                            <Icon
                              as={FiCheckCircle}
                              boxSize={4}
                              color="success.600"
                              flexShrink={0}
                            />
                          ) : (
                            <Spinner
                              size="xs"
                              color="primary.600"
                              flexShrink={0}
                            />
                          )}
                          <Text
                            fontSize="xs"
                            fontWeight={isDone ? "600" : "700"}
                            color={
                              isDone ? "workbench.muted" : "workbench.text"
                            }
                            overflowWrap="anywhere"
                          >
                            {step.label}
                          </Text>
                        </HStack>
                        <Badge
                          flexShrink={0}
                          px={2}
                          py={0.5}
                          borderRadius="full"
                          fontSize="11px"
                          fontWeight="700"
                          textTransform="none"
                          bg={isDone ? "success.50" : "primary.50"}
                          color={isDone ? "success.700" : "primary.700"}
                          border="1px solid"
                          borderColor={isDone ? "success.200" : "primary.200"}
                        >
                          {isDone ? "已完成" : "执行中"}
                        </Badge>
                      </Flex>
                    );
                  })}
                </Stack>
              </Box>
            )}

            {pendingAction && (
              <ActionConfirmCard
                action={pendingAction}
                loading={resuming}
                onConfirm={(edited) => handleResumeAction(true, edited)}
                onCancel={() => handleResumeAction(false)}
              />
            )}

            <div ref={scrollEndRef} />
          </Stack>
        )}
      </Box>

      {/* 底部快捷芯片（已有对话时保留轻量入口）+ 输入区 */}
      <Box
        px={{ base: 3.5, md: 5 }}
        py={3}
        borderTop="1px solid"
        borderColor="workbench.line"
        bg="white"
      >
        {messages.length > 0 && !pendingAction && (
          <Wrap spacing={1.5} mb={2.5}>
            {quickPrompts.slice(0, 3).map((item) => (
              <WrapItem key={item.label}>
                <Button
                  size="xs"
                  minH="28px"
                  variant="ghost"
                  bg="workbench.canvas"
                  color="workbench.muted"
                  fontWeight="500"
                  isDisabled={streaming || resuming}
                  onClick={() => sendMessage(item.prompt, item.mode)}
                  _hover={{ bg: "primary.50", color: "primary.700" }}
                >
                  {item.label}
                </Button>
              </WrapItem>
            ))}
          </Wrap>
        )}

        <Flex gap={2} align="flex-end">
          <Textarea
            flex={1}
            rows={2}
            minH="48px"
            maxH="140px"
            resize="none"
            borderRadius="10px"
            borderColor="neutral.200"
            fontSize="sm"
            placeholder={
              scopeType === "intel"
                ? "追问本公告的资质要求、业绩门槛、风险点，或输入“帮我发起招标解析”..."
                : scopeType === "analysis"
                  ? "提问任意长尾参数、付款节点、评分标准，或要求添加关注点 / 按蓝图建标书..."
                  : "询问企业资质业绩储备、模拟标前评估，或直接声明新的拒投红线..."
            }
            value={input}
            isDisabled={streaming || resuming}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey) {
                e.preventDefault();
                sendMessage(input, "auto");
              }
            }}
            _focusVisible={{
              borderColor: "primary.500",
              boxShadow: "0 0 0 2px var(--chakra-colors-gold-300)",
            }}
          />

          {streaming ? (
            <Button
              h="48px"
              minW="84px"
              borderRadius="10px"
              variant="outline"
              borderColor="error.300"
              color="error.600"
              leftIcon={<FiSquare aria-hidden />}
              onClick={() => abortRef.current?.abort()}
            >
              停止
            </Button>
          ) : (
            <Button
              h="48px"
              minW="88px"
              borderRadius="10px"
              bg="workbench.control"
              color="white"
              leftIcon={<FiSend aria-hidden />}
              isDisabled={!input.trim() || resuming || Boolean(pendingAction)}
              onClick={() => sendMessage(input, "auto")}
              _hover={{ bg: "primary.700" }}
              _active={{ transform: "scale(0.98)" }}
              _focusVisible={{
                boxShadow: "0 0 0 2px var(--chakra-colors-gold-400)",
              }}
            >
              发送
            </Button>
          )}
        </Flex>
      </Box>

      <MemoryManagerModal
        isOpen={memoryModal.isOpen}
        onClose={memoryModal.onClose}
      />
    </Flex>
  );
}
