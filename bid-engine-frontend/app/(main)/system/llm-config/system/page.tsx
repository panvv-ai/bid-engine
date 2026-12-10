"use client";

/* eslint-disable no-nested-ternary */

/* Hallmark · macrostructure: Workbench · genre: modern-minimal · theme: BidEngine deep-sea/gold (preserved tokens)
 * audience: 系统超管 · use: 维护平台级对话模型与全平台统一的 Embedding 向量模型配置 · tone: technical, austere
 * 交互：对话模型（chat）与向量模型（embedding）分区独立生效；每类按 sort 升序取首条字段完整的配置。
 * Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V4
 */
import React, { useMemo, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Divider,
  Flex,
  FormControl,
  FormLabel,
  HStack,
  Input,
  Modal,
  ModalBody,
  ModalCloseButton,
  ModalContent,
  ModalFooter,
  ModalHeader,
  ModalOverlay,
  Skeleton,
  Stack,
  Tab,
  TabList,
  Tabs,
  Text,
  useDisclosure,
  useToast,
} from "@chakra-ui/react";
import { FiEdit3, FiPlus, FiTrash2, FiZap } from "react-icons/fi";

import EmptyState from "@/components/common/empty-state";
import ThemedSelect from "@/components/common/themed-select";
import { PageContent, PageViewport } from "@/components/layout/responsive-page";
import { ModuleWorkbenchHeader } from "@/components/common/module-workbench.mjs";
import {
  useSystemLLMConfigDelete,
  useSystemLLMConfigSave,
  useSystemLLMConfigTest,
  useSystemLLMConfigs,
  type SystemLLMConfig,
} from "@/service/intel";

const FIELD_H = "44px";

type ModelType = "chat" | "embedding";

type ConfigForm = {
  name: string;
  modelType: ModelType;
  baseUrl: string;
  apiKey: string;
  model: string;
  endpointPath: string;
  contextWindowTokens: string;
  maxOutputTokens: string;
  embeddingDim: string;
  sort: string;
};

function makeEmptyForm(modelType: ModelType): ConfigForm {
  return {
    name: "",
    modelType,
    baseUrl: "",
    apiKey: "",
    model: "",
    endpointPath:
      modelType === "embedding" ? "/embeddings" : "/chat/completions",
    contextWindowTokens: "",
    maxOutputTokens: "",
    embeddingDim: "",
    sort: "100",
  };
}

function normalizeModelType(raw?: string): ModelType {
  return raw === "embedding" ? "embedding" : "chat";
}

export default function SystemLLMConfigPage() {
  const toast = useToast();
  const { configs, configsLoading, refreshConfigs } = useSystemLLMConfigs();
  const { saveLoading, fetchCreate, fetchUpdate } = useSystemLLMConfigSave();
  const { deleteLoading, fetchDelete } = useSystemLLMConfigDelete();
  const { testLoading, fetchTest } = useSystemLLMConfigTest();
  const { isOpen, onOpen, onClose } = useDisclosure();

  const [activeTab, setActiveTab] = useState<ModelType>("chat");
  const [editing, setEditing] = useState<SystemLLMConfig | null>(null);
  const [form, setForm] = useState<ConfigForm>(() => makeEmptyForm("chat"));

  const chatConfigs = useMemo(
    () => configs.filter((c) => normalizeModelType(c.model_type) === "chat"),
    [configs],
  );
  const embeddingConfigs = useMemo(
    () =>
      configs.filter((c) => normalizeModelType(c.model_type) === "embedding"),
    [configs],
  );

  const visibleConfigs = activeTab === "embedding" ? embeddingConfigs : chatConfigs;
  const activeId = useMemo(() => {
    const firstComplete = visibleConfigs.find((item) => item.complete);
    return firstComplete?.id ?? null;
  }, [visibleConfigs]);

  const patch = (part: Partial<ConfigForm>) =>
    setForm((prev) => ({ ...prev, ...part }));

  const handleModelTypeChange = (nextType: ModelType) => {
    setForm((prev) => {
      const prevDefault =
        prev.modelType === "embedding" ? "/embeddings" : "/chat/completions";
      const nextDefault =
        nextType === "embedding" ? "/embeddings" : "/chat/completions";
      const shouldSwapEndpoint =
        !prev.endpointPath.trim() || prev.endpointPath.trim() === prevDefault;
      return {
        ...prev,
        modelType: nextType,
        endpointPath: shouldSwapEndpoint ? nextDefault : prev.endpointPath,
      };
    });
  };

  const openCreate = (targetType: ModelType = activeTab) => {
    setEditing(null);
    setForm(makeEmptyForm(targetType));
    onOpen();
  };

  const openEdit = (item: SystemLLMConfig) => {
    const mt = normalizeModelType(item.model_type);
    setEditing(item);
    setForm({
      name: item.name || "",
      modelType: mt,
      baseUrl: item.base_url || "",
      apiKey: "",
      model: item.model || "",
      endpointPath:
        item.endpoint_path ||
        (mt === "embedding" ? "/embeddings" : "/chat/completions"),
      contextWindowTokens: item.context_window_tokens
        ? String(item.context_window_tokens)
        : "",
      maxOutputTokens: item.max_output_tokens
        ? String(item.max_output_tokens)
        : "",
      embeddingDim: item.embedding_dim ? String(item.embedding_dim) : "",
      sort: item.sort ? String(item.sort) : "100",
    });
    onOpen();
  };

  const buildPayload = () => ({
    name: form.name.trim(),
    model_type: form.modelType,
    base_url: form.baseUrl.trim(),
    api_key: form.apiKey.trim(),
    model: form.model.trim(),
    endpoint_path:
      form.endpointPath.trim() ||
      (form.modelType === "embedding" ? "/embeddings" : "/chat/completions"),
    context_window_tokens:
      form.modelType === "chat" && form.contextWindowTokens
        ? Number(form.contextWindowTokens)
        : 0,
    max_output_tokens:
      form.modelType === "chat" && form.maxOutputTokens
        ? Number(form.maxOutputTokens)
        : 0,
    embedding_dim:
      form.modelType === "embedding" && form.embeddingDim
        ? Number(form.embeddingDim)
        : 0,
    sort: form.sort ? Number(form.sort) : 100,
  });

  const handleSubmit = async () => {
    const payload = buildPayload();
    if (!payload.base_url || !payload.model) {
      toast({
        title: "请填写 API 地址与模型名称",
        status: "warning",
        duration: 2500,
        isClosable: true,
      });
      return;
    }
    try {
      if (editing) {
        await fetchUpdate({
          url: `/sys/llm-config/${editing.id}`,
          data: payload,
        });
      } else {
        await fetchCreate({ url: "/sys/llm-config", data: payload });
      }
      toast({
        title: editing ? "配置已更新" : "配置已新增",
        status: "success",
        duration: 2500,
        isClosable: true,
      });
      setActiveTab(form.modelType);
      onClose();
      refreshConfigs();
    } catch (error: any) {
      toast({
        title: "保存失败",
        description:
          error?.response?.data?.message || error?.message || "请稍后重试",
        status: "error",
        duration: 3500,
        isClosable: true,
      });
    }
  };

  const handleTest = async () => {
    try {
      const res = await fetchTest({
        data: {
          id: editing?.id || 0,
          ...buildPayload(),
        },
      });
      const data = res?.data?.data;
      if (
        form.modelType === "embedding" &&
        data?.dimensions &&
        !form.embeddingDim.trim()
      ) {
        patch({ embeddingDim: String(data.dimensions) });
      }
      const desc =
        form.modelType === "embedding"
          ? `模型 ${data?.model || "-"} · 维度 ${data?.dimensions ?? "-"} · 延迟 ${data?.latency_ms ?? "-"} ms`
          : `模型 ${data?.model || "-"} · 延迟 ${data?.latency_ms ?? "-"} ms`;
      toast({
        title: "连通性测试通过",
        description: desc,
        status: "success",
        duration: 4500,
        isClosable: true,
      });
    } catch (error: any) {
      toast({
        title: "连通性测试失败",
        description:
          error?.response?.data?.message || error?.message || "请检查配置",
        status: "error",
        duration: 5000,
        isClosable: true,
      });
    }
  };

  const handleDelete = async (item: SystemLLMConfig) => {
    try {
      await fetchDelete({ url: `/sys/llm-config/${item.id}` });
      toast({
        title: "配置已删除",
        status: "success",
        duration: 2000,
        isClosable: true,
      });
      refreshConfigs();
    } catch (error: any) {
      toast({
        title: "删除失败",
        description: error?.response?.data?.message || "请稍后重试",
        status: "error",
        duration: 3000,
        isClosable: true,
      });
    }
  };

  const isEmbeddingForm = form.modelType === "embedding";

  return (
    <PageViewport bg="workbench.canvas">
      <PageContent py={{ base: 5, md: 6 }}>
        <ModuleWorkbenchHeader
          title="系统模型配置"
          titleSuffix={null}
          activity={
            <Button
              h={FIELD_H}
              colorScheme="primary"
              leftIcon={<FiPlus aria-hidden />}
              onClick={() => openCreate(activeTab)}
              _active={{ transform: "scale(0.98)" }}
            >
              {activeTab === "embedding" ? "新增向量模型" : "新增对话模型"}
            </Button>
          }
        />

        <Tabs
          index={activeTab === "embedding" ? 1 : 0}
          onChange={(idx) => setActiveTab(idx === 1 ? "embedding" : "chat")}
          variant="line"
          colorScheme="primary"
          mb={4}
        >
          <TabList borderColor="neutral.200">
            <Tab
              h={FIELD_H}
              fontWeight="600"
              whiteSpace="nowrap"
              _selected={{ color: "primary.700", borderColor: "primary.600" }}
            >
              对话模型（后台任务）
              <Badge ml={2} colorScheme="neutral" variant="subtle">
                {chatConfigs.length}
              </Badge>
            </Tab>
            <Tab
              h={FIELD_H}
              fontWeight="600"
              whiteSpace="nowrap"
              _selected={{ color: "primary.700", borderColor: "primary.600" }}
            >
              向量模型（Embedding）
              <Badge
                ml={2}
                colorScheme={embeddingConfigs.length > 0 ? "success" : "orange"}
                variant="subtle"
              >
                {embeddingConfigs.length}
              </Badge>
            </Tab>
          </TabList>
        </Tabs>

        <Box
          bg="primary.50"
          borderRadius="lg"
          borderLeftWidth="4px"
          borderLeftColor="primary.400"
          p={4}
          mb={5}
        >
          {activeTab === "embedding" ? (
            <Text fontSize="sm" color="primary.800">
              向量模型由平台统一维护，供企业素材库、招标文档与投标文档的语义检索共享，确保向量空间与维度一致。
              切换向量模型或维度后，建议对企业素材执行一次索引重建。
            </Text>
          ) : (
            <Text fontSize="sm" color="primary.800">
              这份配置供平台级后台任务使用（例如招标情报站的公告打标），与个人“模型配置”互不影响。
              后台任务按 sort 升序取第一条字段完整的配置；调用失败时自动降级到下一候选。
            </Text>
          )}
        </Box>

        {configsLoading ? (
          <Stack spacing={3}>
            {[0, 1].map((key) => (
              <Skeleton key={key} height="120px" borderRadius="xl" />
            ))}
          </Stack>
        ) : visibleConfigs.length === 0 ? (
          <EmptyState
            title={
              activeTab === "embedding"
                ? "还没有配置系统向量模型（Embedding）"
                : "还没有全局对话模型配置"
            }
            description={
              activeTab === "embedding"
                ? "审标、评标与写标的语义向量检索均依赖此处配置，请添加一条 OpenAI 兼容的 Embedding 模型并通过连通性测试。"
                : "未配置时后台任务会回退到 conf/llm-config.yml 中的默认模型；建议至少配置一条可用配置。"
            }
            action={
              <Button
                h={FIELD_H}
                colorScheme="primary"
                onClick={() => openCreate(activeTab)}
              >
                {activeTab === "embedding" ? "新增向量模型" : "新增对话模型"}
              </Button>
            }
          />
        ) : (
          <Stack spacing={3}>
            {visibleConfigs.map((item) => {
              const isCurrent = activeId !== null && item.id === activeId;
              const isEmb = normalizeModelType(item.model_type) === "embedding";
              return (
                <Box
                  key={item.id}
                  bg="white"
                  borderRadius="xl"
                  borderWidth="1px"
                  borderColor={item.complete ? "neutral.100" : "orange.200"}
                  p={{ base: 4, md: 5 }}
                >
                  <Flex
                    justify="space-between"
                    align="flex-start"
                    gap={3}
                    wrap="wrap"
                  >
                    <Box minW={0}>
                      <HStack spacing={2} wrap="wrap">
                        <Text fontWeight="700" color="workbench.text">
                          {item.name || `配置 #${item.id}`}
                        </Text>
                        <Badge
                          colorScheme={isCurrent ? "success" : "neutral"}
                          variant="subtle"
                        >
                          {isCurrent ? "当前生效" : `sort=${item.sort}`}
                        </Badge>
                        {isEmb && item.embedding_dim > 0 && (
                          <Badge colorScheme="primary" variant="subtle">
                            {item.embedding_dim} 维
                          </Badge>
                        )}
                        {!item.complete && (
                          <Badge colorScheme="orange" variant="subtle">
                            字段不完整，会被跳过
                          </Badge>
                        )}
                      </HStack>
                      <Text
                        mt={2}
                        fontSize="sm"
                        color="workbench.muted"
                        overflowWrap="anywhere"
                      >
                        {item.base_url} · {item.model} ·{" "}
                        {item.endpoint_path ||
                          (isEmb ? "/embeddings" : "/chat/completions")}
                      </Text>
                      <Text mt={1} fontSize="sm" color="workbench.muted">
                        API Key：{item.api_key || "未设置"} · 更新时间：
                        {item.update_time || "-"}
                      </Text>
                    </Box>
                    <HStack spacing={2}>
                      <Button
                        h={FIELD_H}
                        size="sm"
                        variant="ghost"
                        leftIcon={<FiEdit3 aria-hidden />}
                        onClick={() => openEdit(item)}
                        _hover={{ bg: "primary.50", color: "primary.700" }}
                      >
                        编辑
                      </Button>
                      <Button
                        h={FIELD_H}
                        size="sm"
                        variant="ghost"
                        color="neutral.500"
                        leftIcon={<FiTrash2 aria-hidden />}
                        isLoading={deleteLoading}
                        onClick={() => handleDelete(item)}
                        _hover={{ bg: "red.50", color: "red.600" }}
                      >
                        删除
                      </Button>
                    </HStack>
                  </Flex>
                </Box>
              );
            })}
          </Stack>
        )}

        <Modal isOpen={isOpen} onClose={onClose} size="lg" isCentered>
          <ModalOverlay />
          <ModalContent maxH="90dvh" overflowY="auto">
            <ModalHeader>
              {editing
                ? isEmbeddingForm
                  ? "编辑系统向量模型"
                  : "编辑全局对话模型"
                : isEmbeddingForm
                  ? "新增系统向量模型"
                  : "新增全局对话模型"}
            </ModalHeader>
            <ModalCloseButton />
            <ModalBody>
              <Stack spacing={4}>
                <HStack spacing={4} wrap="wrap">
                  <FormControl flex={1} minW="180px">
                    <FormLabel fontSize="sm">模型类型</FormLabel>
                    <ThemedSelect
                      size="lg"
                      h={FIELD_H}
                      ariaLabel="模型类型"
                      value={form.modelType}
                      options={[
                        {
                          value: "chat",
                          label: "对话模型（Chat / 后台任务）",
                        },
                        {
                          value: "embedding",
                          label: "向量模型（Embedding）",
                        },
                      ]}
                      onChange={(next) =>
                        handleModelTypeChange(normalizeModelType(next))
                      }
                    />
                  </FormControl>
                  <FormControl flex={1} minW="180px">
                    <FormLabel fontSize="sm">配置名称</FormLabel>
                    <Input
                      h={FIELD_H}
                      value={form.name}
                      onChange={(event) => patch({ name: event.target.value })}
                      placeholder={
                        isEmbeddingForm
                          ? "例如：BGE-M3 / text-embedding-v3"
                          : "例如：DeepSeek 主力"
                      }
                      _focusVisible={{
                        borderColor: "primary.500",
                        boxShadow: "0 0 0 2px var(--chakra-colors-primary-200)",
                      }}
                    />
                  </FormControl>
                </HStack>

                <FormControl isRequired>
                  <FormLabel fontSize="sm">API 地址（base_url）</FormLabel>
                  <Input
                    h={FIELD_H}
                    value={form.baseUrl}
                    onChange={(event) => patch({ baseUrl: event.target.value })}
                    placeholder="https://api.example.com/v1"
                    _focusVisible={{
                      borderColor: "primary.500",
                      boxShadow: "0 0 0 2px var(--chakra-colors-primary-200)",
                    }}
                  />
                </FormControl>

                <FormControl isRequired={!editing}>
                  <FormLabel fontSize="sm">
                    API Key{editing ? "（留空则不修改）" : ""}
                  </FormLabel>
                  <Input
                    h={FIELD_H}
                    type="password"
                    value={form.apiKey}
                    onChange={(event) => patch({ apiKey: event.target.value })}
                    placeholder={editing ? "留空保持原值" : "sk-..."}
                    _focusVisible={{
                      borderColor: "primary.500",
                      boxShadow: "0 0 0 2px var(--chakra-colors-primary-200)",
                    }}
                  />
                </FormControl>

                <HStack spacing={4} wrap="wrap">
                  <FormControl flex={1} minW="180px" isRequired>
                    <FormLabel fontSize="sm">模型名称</FormLabel>
                    <Input
                      h={FIELD_H}
                      value={form.model}
                      onChange={(event) => patch({ model: event.target.value })}
                      placeholder={
                        isEmbeddingForm
                          ? "text-embedding-v3"
                          : "deepseek-v4-flash"
                      }
                      _focusVisible={{
                        borderColor: "primary.500",
                        boxShadow: "0 0 0 2px var(--chakra-colors-primary-200)",
                      }}
                    />
                  </FormControl>
                  <FormControl flex={1} minW="180px">
                    <FormLabel fontSize="sm">端点路径</FormLabel>
                    <Input
                      h={FIELD_H}
                      value={form.endpointPath}
                      onChange={(event) =>
                        patch({ endpointPath: event.target.value })
                      }
                      placeholder={
                        isEmbeddingForm ? "/embeddings" : "/chat/completions"
                      }
                      _focusVisible={{
                        borderColor: "primary.500",
                        boxShadow: "0 0 0 2px var(--chakra-colors-primary-200)",
                      }}
                    />
                  </FormControl>
                </HStack>

                {isEmbeddingForm ? (
                  <HStack spacing={4} wrap="wrap">
                    <FormControl maxW="240px">
                      <FormLabel fontSize="sm">向量维度（留空自动探测）</FormLabel>
                      <Input
                        h={FIELD_H}
                        inputMode="numeric"
                        value={form.embeddingDim}
                        onChange={(event) =>
                          patch({ embeddingDim: event.target.value })
                        }
                        placeholder="如 1024 或 1536"
                        _focusVisible={{
                          borderColor: "primary.500",
                          boxShadow:
                            "0 0 0 2px var(--chakra-colors-primary-200)",
                        }}
                      />
                    </FormControl>
                    <FormControl maxW="160px">
                      <FormLabel fontSize="sm">sort（越小越优先）</FormLabel>
                      <Input
                        h={FIELD_H}
                        inputMode="numeric"
                        value={form.sort}
                        onChange={(event) => patch({ sort: event.target.value })}
                        _focusVisible={{
                          borderColor: "primary.500",
                          boxShadow:
                            "0 0 0 2px var(--chakra-colors-primary-200)",
                        }}
                      />
                    </FormControl>
                  </HStack>
                ) : (
                  <HStack spacing={4} wrap="wrap">
                    <FormControl maxW="200px">
                      <FormLabel fontSize="sm">上下文窗口</FormLabel>
                      <Input
                        h={FIELD_H}
                        inputMode="numeric"
                        value={form.contextWindowTokens}
                        onChange={(event) =>
                          patch({ contextWindowTokens: event.target.value })
                        }
                        placeholder="留空使用默认"
                        _focusVisible={{
                          borderColor: "primary.500",
                          boxShadow:
                            "0 0 0 2px var(--chakra-colors-primary-200)",
                        }}
                      />
                    </FormControl>
                    <FormControl maxW="200px">
                      <FormLabel fontSize="sm">单次输出上限</FormLabel>
                      <Input
                        h={FIELD_H}
                        inputMode="numeric"
                        value={form.maxOutputTokens}
                        onChange={(event) =>
                          patch({ maxOutputTokens: event.target.value })
                        }
                        placeholder="留空使用默认"
                        _focusVisible={{
                          borderColor: "primary.500",
                          boxShadow:
                            "0 0 0 2px var(--chakra-colors-primary-200)",
                        }}
                      />
                    </FormControl>
                    <FormControl maxW="160px">
                      <FormLabel fontSize="sm">sort（越小越优先）</FormLabel>
                      <Input
                        h={FIELD_H}
                        inputMode="numeric"
                        value={form.sort}
                        onChange={(event) => patch({ sort: event.target.value })}
                        _focusVisible={{
                          borderColor: "primary.500",
                          boxShadow:
                            "0 0 0 2px var(--chakra-colors-primary-200)",
                        }}
                      />
                    </FormControl>
                  </HStack>
                )}
              </Stack>
            </ModalBody>
            <Divider />
            <ModalFooter gap={3} flexWrap="wrap">
              <Button
                h={FIELD_H}
                variant="outline"
                borderColor="neutral.200"
                leftIcon={<FiZap aria-hidden />}
                isLoading={testLoading}
                loadingText="测试中"
                onClick={handleTest}
                _hover={{ borderColor: "primary.300", color: "primary.600" }}
              >
                连通性测试
              </Button>
              <Button variant="ghost" h={FIELD_H} onClick={onClose}>
                取消
              </Button>
              <Button
                h={FIELD_H}
                colorScheme="primary"
                isLoading={saveLoading}
                loadingText="保存中"
                onClick={handleSubmit}
                _active={{ transform: "scale(0.98)" }}
              >
                保存
              </Button>
            </ModalFooter>
          </ModalContent>
        </Modal>
      </PageContent>
    </PageViewport>
  );
}
