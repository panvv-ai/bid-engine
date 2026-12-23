"use client";

/* Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V4 */
/* Hallmark · component: outline-chat-panel · genre: modern-minimal · theme: smart-bid (existing tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (workbench.text on workbench.paper, white on primary.600, gray.600 on neutral.50)
 */
import { useCallback, useEffect, useRef, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Collapse,
  Flex,
  IconButton,
  Link,
  Progress,
  Spinner,
  Stack,
  Text,
  Textarea,
} from "@chakra-ui/react";
import {
  FiCheckCircle,
  FiChevronDown,
  FiChevronUp,
  FiExternalLink,
  FiSend,
  FiStopCircle,
} from "react-icons/fi";
import { LuSparkles } from "react-icons/lu";
import {
  streamOutlineAiChat,
  type OutlineAiChatResult,
  type OutlineAiChatSummary,
  type OutlineAiChatTrace,
} from "@/service/bid-gen";

type ChatMessage = {
  id: string;
  role: "user" | "assistant" | "error";
  content: string;
  summary?: OutlineAiChatSummary;
};

type Props = {
  projectId: number;
  projectName: string;
  createType: "blank" | "template";
  hasOutline: boolean;
  onOutlineUpdated: (res: OutlineAiChatResult) => void;
};

const BLANK_QUICK_PROMPTS = [
  "这是一个智慧水务/政务信息化软件项目，请规划一套完整商业标书大纲，包含商务函件、资质业绩、系统架构与实施方案、项目团队和售后保障",
  "这是一个系统集成与工程施工项目，请按“商务标”与“技术标”两大分册组织一级大章，突出施工组织、质量安全与进度保障",
  "这是一个政企运维技术服务外包项目，请生成标书大纲，重点强化驻场团队配置、SLA 服务等级承诺与 7×24 应急响应预案",
];

const TEMPLATE_QUICK_PROMPTS = [
  "检查当前模板大纲，补充缺失的高分技术方案子章节与项目重难点应对措施",
  "按“商务标”与“技术标”两大分册重新规整一级大章和子章节编号",
  "精简冗余小节，保留全部必交商务函件、资质业绩证明与核心技术方案章节",
];

function formatTokens(n?: number): string {
  if (!n || n <= 0) return "0";
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`;
  return String(n);
}

export default function OutlineChatPanel({
  projectId,
  projectName,
  createType,
  hasOutline,
  onOutlineUpdated,
}: Props) {
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [input, setInput] = useState("");
  const [running, setRunning] = useState(false);
  const [hasPrompted, setHasPrompted] = useState(false);
  const [traces, setTraces] = useState<OutlineAiChatTrace[]>([]);
  const [lastSummary, setLastSummary] = useState<OutlineAiChatSummary | null>(
    null,
  );
  const [traceExpanded, setTraceExpanded] = useState(false);
  const [elapsedSec, setElapsedSec] = useState(0);
  const abortRef = useRef<AbortController | null>(null);
  const listEndRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!running) return;
    setElapsedSec(0);
    const timer = window.setInterval(() => {
      setElapsedSec((prev) => prev + 1);
    }, 1000);
    return () => window.clearInterval(timer);
  }, [running]);

  useEffect(() => {
    listEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [messages, traces]);

  const sendPrompt = useCallback(
    async (rawText: string) => {
      const text = rawText.trim();
      if (!text || running || !projectId) return;

      setHasPrompted(true);
      setInput("");
      setRunning(true);
      setTraces([
        {
          step_key: "init",
          title: "正在连接 LangGraph 大纲规划引擎…",
          status: "running",
          progress: 8,
        },
      ]);
      setMessages((prev) => [
        ...prev,
        { id: `u-${Date.now()}`, role: "user", content: text },
      ]);

      const ctrl = new AbortController();
      abortRef.current = ctrl;

      try {
        await streamOutlineAiChat(
          { projectId, message: text },
          {
            onTrace: (t) => {
              setTraces((prev) => {
                const idx = prev.findIndex(
                  (item) => item.step_key && item.step_key === t.step_key,
                );
                if (idx >= 0) {
                  const next = [...prev];
                  next[idx] = t;
                  return next;
                }
                return [...prev, t];
              });
            },
            onResult: (res) => {
              setLastSummary(res.summary || null);
              if (Array.isArray(res.traces) && res.traces.length > 0) {
                setTraces(res.traces);
              }
              setMessages((prev) => [
                ...prev,
                {
                  id: `a-${Date.now()}`,
                  role: "assistant",
                  content: res.assistantReply,
                  summary: res.summary,
                },
              ]);
              onOutlineUpdated(res);
            },
            onError: (errMsg) => {
              setMessages((prev) => [
                ...prev,
                {
                  id: `e-${Date.now()}`,
                  role: "error",
                  content: errMsg,
                },
              ]);
            },
          },
          ctrl.signal,
        );
      } catch (e: any) {
        if (e?.name !== "AbortError") {
          setMessages((prev) => [
            ...prev,
            {
              id: `e-${Date.now()}`,
              role: "error",
              content: e?.message || "连接异常，请稍后重试",
            },
          ]);
        }
      } finally {
        setRunning(false);
        abortRef.current = null;
      }
    },
    [onOutlineUpdated, projectId, running],
  );

  const handleStop = () => {
    abortRef.current?.abort();
    setRunning(false);
  };

  const quickPrompts =
    createType === "blank" ? BLANK_QUICK_PROMPTS : TEMPLATE_QUICK_PROMPTS;
  const latestTrace = traces[traces.length - 1];
  const progressPct = running
    ? Math.max(8, Math.min(98, Number(latestTrace?.progress || 15)))
    : lastSummary
      ? 100
      : 0;

  return (
    <Flex
      direction="column"
      h="full"
      minH="420px"
      bg="workbench.paper"
      border="1px solid"
      borderColor="workbench.line"
      borderRadius="14px"
      overflow="hidden"
    >
      {/* 头部标题 + 模型与 Token 遥测 */}
      <Box
        px={4}
        py={3}
        borderBottom="1px solid"
        borderColor="workbench.line"
        bg="white"
        flexShrink={0}
      >
        <Flex align="center" justify="space-between" gap={2}>
          <Flex align="center" gap={2} minW={0}>
            <Flex
              w="7"
              h="7"
              borderRadius="lg"
              align="center"
              justify="center"
              bgGradient="linear(to-br, primary.600, gold.500)"
              color="white"
              flexShrink={0}
            >
              <LuSparkles size={14} />
            </Flex>
            <Box minW={0}>
              <Text
                fontSize="sm"
                fontWeight="700"
                color="workbench.text"
                fontStyle="normal"
                noOfLines={1}
              >
                大纲助手
              </Text>
              <Text fontSize="11px" color="workbench.muted" noOfLines={1}>
                {createType === "blank"
                  ? "支持多轮对话从零规划并迭代商业标书大纲"
                  : "支持对模板提炼的大纲进行多轮自然语言微调"}
              </Text>
            </Box>
          </Flex>
          {traces.length > 0 && (
            <Button
              size="xs"
              variant="ghost"
              color="gray.500"
              px={1.5}
              rightIcon={
                traceExpanded ? <FiChevronUp size={12} /> : <FiChevronDown size={12} />
              }
              onClick={() => setTraceExpanded((v) => !v)}
            >
              执行细节
            </Button>
          )}
        </Flex>

        {/* 执行进度 / 模型与 Token / Langfuse 遥测栏 */}
        {(running || lastSummary) && (
          <Box mt={2.5} pt={2} borderTop="1px solid" borderColor="gray.100">
            <Flex align="center" justify="space-between" gap={2} mb={1}>
              <Flex align="center" gap={1.5} minW={0}>
                {running ? (
                  <Spinner size="xs" color="primary.500" />
                ) : (
                  <FiCheckCircle
                    size={12}
                    color="var(--chakra-colors-success-500)"
                  />
                )}
                <Text fontSize="11px" color="gray.700" noOfLines={1}>
                  {running
                    ? `${latestTrace?.title || "规划中…"}（${elapsedSec}s）`
                    : `已完成 · ${lastSummary?.total_nodes || 0} 个章节`}
                </Text>
              </Flex>
              {lastSummary?.langfuse_trace_url && (
                <Link
                  href={lastSummary.langfuse_trace_url}
                  isExternal
                  fontSize="11px"
                  color="primary.600"
                  display="inline-flex"
                  alignItems="center"
                  gap={1}
                  flexShrink={0}
                >
                  Langfuse
                  <FiExternalLink size={10} />
                </Link>
              )}
            </Flex>
            {running && (
              <Progress
                value={progressPct}
                size="xs"
                colorScheme="primary"
                borderRadius="full"
                mb={1}
              />
            )}
            {lastSummary && !running && (
              <Flex wrap="wrap" gap={2} fontSize="11px" color="gray.500">
                {lastSummary.model && <Text>模型：{lastSummary.model}</Text>}
                <Text>
                  Token 用量：输入 {formatTokens(lastSummary.input_tokens)} / 输出{" "}
                  {formatTokens(lastSummary.output_tokens)}
                </Text>
              </Flex>
            )}
            <Collapse in={traceExpanded} animateOpacity>
              <Stack spacing={1} mt={2} p={2} borderRadius="lg" bg="neutral.50">
                {traces.map((t, idx) => (
                  <Flex
                    key={`${t.step_key || idx}-${idx}`}
                    align="center"
                    justify="space-between"
                    gap={2}
                    fontSize="11px"
                  >
                    <Text color="gray.700" noOfLines={1}>
                      {t.title}
                    </Text>
                    <Badge
                      fontSize="10px"
                      colorScheme={t.status === "succeeded" ? "green" : "blue"}
                      variant="subtle"
                      flexShrink={0}
                    >
                      {t.status === "succeeded" ? "完成" : "执行中"}
                    </Badge>
                  </Flex>
                ))}
              </Stack>
            </Collapse>
          </Box>
        )}
      </Box>

      {/* 对话消息区 */}
      <Box flex="1" minH={0} overflowY="auto" px={3.5} py={3} bg="workbench.canvas">
        {messages.length === 0 ? (
          <Box>
            <Box
              p={3}
              borderRadius="xl"
              bg="white"
              border="1px solid"
              borderColor="workbench.line"
              mb={3}
            >
              <Text fontSize="xs" color="gray.700" lineHeight="1.65">
                {createType === "blank" && !hasOutline
                  ? `您好！请告诉我“${projectName || "本项目"}”的行业领域、采购内容、预算规模或特殊要求（如暗标、分册），我将为您直接生成完整的商业标书大纲，并同步预检企业素材库就绪度。`
                  : "您可以用自然语言要求我拆分章节、新增技术或售后子节、合并调整目录层级，左侧大纲树会实时同步更新。"}
              </Text>
            </Box>

            {/* 初始 3 条推荐问：一旦发送过提问即取消渲染 */}
            {!hasPrompted && (
              <Stack spacing={2}>
                <Text fontSize="11px" fontWeight="600" color="workbench.muted">
                  快捷引导（点击直接生成）：
                </Text>
                {quickPrompts.map((prompt) => (
                  <Button
                    key={prompt}
                    size="xs"
                    h="auto"
                    py={2}
                    px={3}
                    variant="outline"
                    bg="white"
                    borderColor="gray.200"
                    color="gray.700"
                    fontWeight="500"
                    textAlign="left"
                    whiteSpace="normal"
                    justifyContent="flex-start"
                    lineHeight="1.5"
                    borderRadius="lg"
                    _hover={{ borderColor: "primary.400", bg: "primary.50", color: "primary.700" }}
                    onClick={() => void sendPrompt(prompt)}
                  >
                    {prompt}
                  </Button>
                ))}
              </Stack>
            )}
          </Box>
        ) : (
          <Stack spacing={2.5}>
            {messages.map((m) => (
              <Flex
                key={m.id}
                justify={m.role === "user" ? "flex-end" : "flex-start"}
              >
                <Box
                  maxW="92%"
                  px={3}
                  py={2}
                  borderRadius="xl"
                  fontSize="xs"
                  lineHeight="1.6"
                  bg={
                    m.role === "user"
                      ? "primary.600"
                      : m.role === "error"
                        ? "error.50"
                        : "white"
                  }
                  color={
                    m.role === "user"
                      ? "white"
                      : m.role === "error"
                        ? "error.700"
                        : "gray.800"
                  }
                  border={m.role === "user" ? "none" : "1px solid"}
                  borderColor={
                    m.role === "error" ? "error.200" : "workbench.line"
                  }
                >
                  <Text whiteSpace="pre-wrap">{m.content}</Text>
                  {m.summary && (
                    <Flex wrap="wrap" gap={1.5} mt={2} pt={1.5} borderTop="1px solid" borderColor="gray.100">
                      <Badge fontSize="10px" colorScheme="blue" variant="subtle">
                        共 {m.summary.total_nodes} 章
                      </Badge>
                      {m.summary.materials_total > 0 && (
                        <Badge fontSize="10px" colorScheme="orange" variant="subtle">
                          素材预检 {m.summary.materials_ready}/{m.summary.materials_total}
                        </Badge>
                      )}
                    </Flex>
                  )}
                </Box>
              </Flex>
            ))}
            <div ref={listEndRef} />
          </Stack>
        )}
      </Box>

      {/* 底部输入栏 */}
      <Box
        p={3}
        bg="white"
        borderTop="1px solid"
        borderColor="workbench.line"
        flexShrink={0}
      >
        <Flex gap={2} align="flex-end">
          <Textarea
            size="sm"
            rows={2}
            resize="none"
            borderRadius="lg"
            bg="neutral.50"
            borderColor="gray.200"
            placeholder={
              createType === "blank"
                ? "描述项目背景与大纲需求，如“智慧园区物联网建设，预算600万，暗标”…"
                : "输入大纲微调要求，如“把技术方案拆分为架构、安全、实施三个子章”…"
            }
            value={input}
            isDisabled={running}
            _focusVisible={{
              bg: "white",
              borderColor: "primary.500",
              boxShadow: "0 0 0 2px var(--chakra-colors-primary-200)",
            }}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey) {
                e.preventDefault();
                void sendPrompt(input);
              }
            }}
          />
          {running ? (
            <IconButton
              aria-label="停止生成"
              icon={<FiStopCircle size={16} />}
              colorScheme="red"
              variant="outline"
              size="md"
              borderRadius="lg"
              onClick={handleStop}
            />
          ) : (
            <IconButton
              aria-label="发送大纲规划指令"
              icon={<FiSend size={15} />}
              colorScheme="primary"
              size="md"
              borderRadius="lg"
              isDisabled={!input.trim()}
              onClick={() => void sendPrompt(input)}
            />
          )}
        </Flex>
      </Box>
    </Flex>
  );
}
