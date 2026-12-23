"use client";

/* Hallmark · pre-emit critique: P5 H5 E5 S5 R5 V4 */
/* Hallmark · component: material-asset-center · genre: modern-minimal · theme: smart-bid (existing tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (neutral.900 on white, error.700 on error.50, warning.700 on warning.50, success.700 on success.50)
 */
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Card,
  CardBody,
  Flex,
  FormControl,
  FormLabel,
  Heading,
  IconButton,
  Image,
  Input,
  Modal,
  ModalBody,
  ModalCloseButton,
  ModalContent,
  ModalFooter,
  ModalHeader,
  ModalOverlay,
  SimpleGrid,
  Text,
  Textarea,
  Tooltip,
} from "@chakra-ui/react";
import {
  AddIcon,
  CloseIcon,
  DeleteIcon,
  EditIcon,
  RepeatIcon,
} from "@chakra-ui/icons";
import { useRouter } from "next/navigation";
import { usePagination } from "@ajna/pagination";

import CommonForm from "@/components/common-form";
import ThemedSelect from "@/components/common/themed-select";
import TableFooter from "@/components/common/table-footer";
import DeleteConfirmModal from "@/components/common/delete-confirm-modal";
import { useCustomToast } from "@/hooks/useCustomToast";
import {
  useMaterialAssetStats,
  useMaterialIndexRebuild,
} from "@/service/material";
import { toFormData } from "@/utils";
import type { FormItemType } from "@/components/common-form";
import {
  PageContent,
  PageViewport,
} from "@/components/layout/responsive-page";
import {
  ASSET_TYPE_CONFIGS,
  formatAmountCN,
  type MaterialAssetType,
} from "./asset-schema";

export interface TypeListPageProps {
  type: string;
  typeName: string;
  addButtonLabel: string;
  fileAccept: string;
  uploadHint: string;
  descPlaceholder: string;
  fetchList: (config: any) => Promise<any>;
  listLoading: boolean;
  fetchAdd: (config: any) => Promise<any>;
  addLoading: boolean;
  fetchUpdate: (config: any) => Promise<any>;
  updateLoading: boolean;
  fetchDelete: (config: any) => Promise<any>;
  deleteLoading: boolean;
}

const VALIDITY_META: Record<
  string,
  { label: string; bg: string; color: string }
> = {
  valid: { label: "有效", bg: "success.50", color: "success.700" },
  expiring_soon: { label: "30天内临期", bg: "warning.50", color: "warning.700" },
  expired: { label: "已过期", bg: "error.50", color: "error.700" },
};

const INDEX_META: Record<
  string,
  { label: string; bg: string; color: string }
> = {
  synced: { label: "已建索引", bg: "success.50", color: "success.700" },
  pending: { label: "待同步索引", bg: "neutral.100", color: "gray.600" },
  failed: { label: "索引异常", bg: "error.50", color: "error.700" },
};

function fileGroupByExt(ext: string) {
  const e = ext.toLowerCase();
  if ([".jpg", ".jpeg", ".png"].includes(e)) return "image";
  if ([".doc", ".docx", ".pdf"].includes(e)) return "doc";
  return "";
}

function validateFiles(files: File[]) {
  if (!files?.length) return { ok: true, msg: "" };
  if (files.length > 5) return { ok: false, msg: "单次不超过 5 个文件" };
  for (const f of files) {
    const ext = `.${f.name.split(".").pop() || ""}`.toLowerCase();
    const group = fileGroupByExt(ext);
    if (!group) return { ok: false, msg: "不支持的文件类型" };
    if (group === "image" && f.size > 5 * 1024 * 1024)
      return { ok: false, msg: "图片大小不能超过 5MB" };
    if (group === "doc" && f.size > 200 * 1024 * 1024)
      return { ok: false, msg: "文档大小不能超过 200MB" };
  }
  return { ok: true, msg: "" };
}

function extractHighlights(type: string, item: any): string[] {
  const out: string[] = [];
  const attrs = item?.attrs || {};
  if (type === "qualification") {
    if (attrs.cert_level) out.push(`等级：${attrs.cert_level}`);
    if (attrs.issuing_authority) out.push(`发证：${attrs.issuing_authority}`);
    if (item.valid_to) out.push(`有效期至：${item.valid_to}`);
  } else if (type === "performance") {
    if (attrs.client_name) out.push(`甲方：${attrs.client_name}`);
    const amt = formatAmountCN(item.contract_amount);
    if (amt) out.push(`金额：${amt}`);
    if (item.project_date) out.push(`日期：${item.project_date}`);
  } else if (type === "personnel") {
    if (attrs.person_name) out.push(`姓名：${attrs.person_name}`);
    if (attrs.title) out.push(`职称/执业：${attrs.title}`);
    if (attrs.work_years) out.push(`年限：${attrs.work_years}`);
    if (item.valid_to) out.push(`有效期至：${item.valid_to}`);
  } else if (type === "product") {
    if (attrs.brand || attrs.model) {
      out.push(`品牌型号：${[attrs.brand, attrs.model].filter(Boolean).join(" ")}`);
    }
    if (attrs.cert_no) out.push(`编号：${attrs.cert_no}`);
    if (item.valid_to) out.push(`有效期至：${item.valid_to}`);
  } else if (type === "template") {
    if (attrs.industry) out.push(`行业：${attrs.industry}`);
  }
  return out;
}

export default function MaterialTypeListPage(props: TypeListPageProps) {
  const {
    type,
    typeName,
    addButtonLabel,
    fileAccept,
    uploadHint,
    descPlaceholder,
    fetchList,
    listLoading,
    fetchAdd,
    addLoading,
    fetchUpdate,
    updateLoading,
    fetchDelete,
    deleteLoading,
  } = props;

  const showToast = useCustomToast();
  const router = useRouter();
  const { rebuildLoading, fetchRebuild } = useMaterialIndexRebuild();
  const { statsData, fetchStats } = useMaterialAssetStats();
  const [rebuildingId, setRebuildingId] = useState<number | null>(null);
  const [rebuildingType, setRebuildingType] = useState(false);

  const assetConfig =
    ASSET_TYPE_CONFIGS[type as MaterialAssetType] ||
    ASSET_TYPE_CONFIGS.qualification;
  const detailRoutePrefix =
    type === "product" ? "/material/products" : `/material/${type}`;

  const {
    currentPage,
    setCurrentPage,
    setPageSize,
    pageSize,
    pagesCount,
    pages,
  } = usePagination({
    total: 0,
    limits: { outer: 1, inner: 1 },
    initialState: { currentPage: 1, pageSize: 12 },
  });
  const [searchForm, setSearchForm] = useState<any>({});
  const [validFilter, setValidFilter] = useState<string>("");
  const [totalNum, setTotalNum] = useState(0);
  const [listItems, setListItems] = useState<any[]>([]);
  const [listApiError, setListApiError] = useState({
    isError: false,
    message: "",
  });

  const [modalOpen, setModalOpen] = useState(false);
  const [modalMode, setModalMode] = useState<"add" | "edit">("add");
  const [modalInitial, setModalInitial] = useState<any>(null);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteRow, setDeleteRow] = useState<any>(null);

  const formItems: FormItemType[] = useMemo(
    () => [
      {
        name: "keyword",
        placeholder: "按名称、标签、型号、人员姓名或描述筛选",
        type: "input",
        icon: true,
        props: { mr: 4, mb: 2, borderRadius: "full", h: "9", inputw: "22rem" },
      },
    ],
    [],
  );

  const refreshStats = useCallback(() => {
    void fetchStats().catch(() => {});
  }, [fetchStats]);

  const refreshList = useCallback(
    (override?: any) => {
      const mergedParams: Record<string, any> = {
        pageNum: currentPage,
        pageSize,
        ...searchForm,
        ...(validFilter ? { validStatus: validFilter } : {}),
        ...(override || {}),
      };
      return fetchList({ params: mergedParams })
        .then((res: any) => {
          if (res?.data?.code === 0) {
            const nextList = res?.data?.data?.list || [];
            const nextTotal = res?.data?.data?.total || 0;
            setListApiError({ isError: false, message: "" });
            setListItems(nextList);
            setTotalNum(Number(nextTotal) || 0);
            return;
          }
          const msg = res?.data?.message || "查询失败";
          setListApiError({ isError: true, message: msg });
          setListItems([]);
          setTotalNum(0);
        })
        .catch(() => {
          setListApiError({ isError: true, message: "网络异常，请稍后重试" });
          setListItems([]);
          setTotalNum(0);
        });
    },
    [currentPage, pageSize, searchForm, validFilter, fetchList],
  );

  useEffect(() => {
    refreshList();
  }, [refreshList]);

  useEffect(() => {
    refreshStats();
  }, [refreshStats]);

  const handleFormChange = useCallback(
    (values: any) => {
      setSearchForm(values || {});
      setCurrentPage(1);
    },
    [setCurrentPage],
  );

  const handleAdd = () => {
    setModalMode("add");
    setModalInitial(null);
    setModalOpen(true);
  };

  const handleRebuildTypeIndex = useCallback(async () => {
    setRebuildingType(true);
    try {
      const res: any = await fetchRebuild({ data: { material_type: type } });
      if (res?.data?.code === 0) {
        const d = res?.data?.data || {};
        showToast({
          title: `${typeName}向量索引已全量重建（同步 ${d.upserted || 0} 条）`,
          status: "success",
        });
        refreshList();
        refreshStats();
        return;
      }
      showToast({
        title: res?.data?.message || "重建索引失败",
        status: "error",
      });
    } catch (err: any) {
      showToast({
        title:
          err?.response?.data?.message ||
          "重建向量索引失败，请检查系统模型配置与 Agent 服务",
        status: "error",
      });
    } finally {
      setRebuildingType(false);
    }
  }, [fetchRebuild, refreshList, refreshStats, showToast, type, typeName]);

  const handleRebuildOneIndex = useCallback(
    async (row: any) => {
      if (!row?.id) return;
      setRebuildingId(row.id);
      try {
        const res: any = await fetchRebuild({
          data: { material_type: type, material_ids: [row.id] },
        });
        if (res?.data?.code === 0) {
          const d = res?.data?.data || {};
          const dimText = d.embedding_dim ? `（维度 ${d.embedding_dim}）` : "";
          showToast({
            title: `“${row.name || "该素材"}”向量索引已更新${dimText}`,
            status: "success",
          });
          refreshList();
          refreshStats();
          return;
        }
        showToast({
          title: res?.data?.message || "重建该素材向量索引失败",
          status: "error",
        });
      } catch (err: any) {
        showToast({
          title:
            err?.response?.data?.message ||
            "重建该素材向量索引失败，请检查向量模型与服务状态",
          status: "error",
        });
      } finally {
        setRebuildingId(null);
      }
    },
    [fetchRebuild, refreshList, refreshStats, showToast, type],
  );

  const handleEdit = (row: any) => {
    setModalMode("edit");
    setModalInitial(row);
    setModalOpen(true);
  };

  const handleDelete = (row: any) => {
    setDeleteRow(row);
    setDeleteOpen(true);
  };

  const handleConfirmDelete = async () => {
    if (!deleteRow) return;
    const res = await fetchDelete({ url: `/material/assets/${deleteRow.id}` });
    if (res?.data?.code === 0) {
      showToast({ title: "删除成功", status: "success" });
      setDeleteOpen(false);
      setDeleteRow(null);
      refreshList({ ...searchForm, pageNum: 1, pageSize });
      refreshStats();
      return;
    }
    showToast({ title: res?.data?.message || "删除失败", status: "error" });
  };

  const handleSubmitModal = async (payload: any) => {
    const {
      files,
      name,
      subType,
      description,
      tags,
      attrs,
      validFrom,
      validTo,
      contractAmount,
      projectDate,
    } = payload;

    if (modalMode === "add") {
      const formObj: Record<string, any> = {
        name,
        type,
        asset_type: type,
        sub_type: subType || "",
        description: description || "",
        tags: JSON.stringify(tags || []),
        attrs: JSON.stringify(attrs || {}),
        valid_from: validFrom || "",
        valid_to: validTo || "",
        contract_amount: contractAmount || "",
        project_date: projectDate || "",
      };
      if (files && files.length > 0) {
        formObj.file = files;
      }
      const formData = toFormData(formObj);
      const res = await fetchAdd({ data: formData });
      if (res?.data?.code === 0) {
        showToast({
          title: "新增成功，系统正在后台执行 OCR 提取与向量索引同步",
          status: "success",
        });
        setModalOpen(false);
        refreshList({ ...searchForm, pageNum: 1, pageSize });
        refreshStats();
        return;
      }
      showToast({ title: res?.data?.message || "新增失败", status: "error" });
      return;
    }

    const id = modalInitial?.id;
    const res = await fetchUpdate({
      url: `/material/assets/${id}`,
      data: {
        name,
        type,
        sub_type: subType || "",
        description: description || "",
        tags: tags || [],
        attrs: attrs || {},
        valid_from: validFrom || "",
        valid_to: validTo || "",
        contract_amount: contractAmount || "",
        project_date: projectDate || "",
      },
    });
    if (res?.data?.code === 0) {
      showToast({ title: "更新成功", status: "success" });
      setModalOpen(false);
      refreshList();
      refreshStats();
      return;
    }
    showToast({ title: res?.data?.message || "更新失败", status: "error" });
  };

  const itemActions = useMemo(
    () => (row: any) => (
      <Flex gap={1}>
        <Tooltip label="重建该资产 OCR 与向量索引" hasArrow>
          <IconButton
            aria-label="重建该资产向量索引"
            icon={<RepeatIcon />}
            size="sm"
            variant="ghost"
            color="neutral.600"
            isLoading={rebuildingId === row.id}
            isDisabled={rebuildLoading && rebuildingId !== row.id}
            _hover={{ bg: "primary.50", color: "primary.700" }}
            onClick={(e) => {
              e.stopPropagation();
              handleRebuildOneIndex(row);
            }}
          />
        </Tooltip>
        <Tooltip label="编辑结构化信息" hasArrow>
          <IconButton
            aria-label="edit"
            icon={<EditIcon />}
            size="sm"
            variant="ghost"
            onClick={(e) => {
              e.stopPropagation();
              handleEdit(row);
            }}
          />
        </Tooltip>
        <Tooltip label="删除" hasArrow>
          <IconButton
            aria-label="delete"
            icon={<DeleteIcon />}
            size="sm"
            variant="ghost"
            color="red.600"
            onClick={(e) => {
              e.stopPropagation();
              handleDelete(row);
            }}
          />
        </Tooltip>
      </Flex>
    ),
    [handleRebuildOneIndex, rebuildLoading, rebuildingId],
  );

  const currentTypeCount = statsData?.by_type?.[type] ?? totalNum;

  return (
    <PageViewport className="thin-scrollbars">
      <PageContent
        py={{ base: 5, md: 6 }}
        bg="white"
        borderBottom="1px solid"
        borderColor="neutral.100"
      >
        <Flex justify="space-between" align="center" wrap="wrap" gap={4}>
          <Box>
            <Heading
              fontSize="1.75rem"
              fontWeight="700"
              color="neutral.900"
              fontStyle="normal"
            >
              {typeName}
            </Heading>
            <Text color="neutral.500" fontSize="sm">
              投标资产中心 · 供写标举证、蓝图预检、评标问标与审标交叉核验统一检索
            </Text>
          </Box>
          <Flex gap={2.5} wrap="wrap">
            <Button
              variant="outline"
              borderColor="gray.200"
              color="gray.700"
              leftIcon={<RepeatIcon />}
              isLoading={rebuildingType}
              loadingText="同步中…"
              onClick={handleRebuildTypeIndex}
            >
              重建本类索引
            </Button>
            <Button
              colorScheme="primary"
              leftIcon={<AddIcon />}
              shadow="md"
              onClick={handleAdd}
            >
              {addButtonLabel}
            </Button>
          </Flex>
        </Flex>

        {/* 资产健康度与全局概览条 */}
        {statsData && (
          <Flex
            mt={4}
            pt={3.5}
            borderTop="1px solid"
            borderColor="gray.100"
            align="center"
            wrap="wrap"
            gap={2.5}
          >
            <Badge
              px={2.5}
              py={1}
              borderRadius="full"
              fontSize="xs"
              bg="primary.50"
              color="primary.700"
            >
              本类资产 {currentTypeCount} 项 · 全库共 {statsData.total || 0} 项
            </Badge>
            <Badge
              px={2.5}
              py={1}
              borderRadius="full"
              fontSize="xs"
              bg="success.50"
              color="success.700"
            >
              向量索引就绪 {statsData.indexed_count || 0} / {statsData.total || 0}
            </Badge>
            {Number(statsData.expiring_soon || 0) > 0 && (
              <Badge
                px={2.5}
                py={1}
                borderRadius="full"
                fontSize="xs"
                bg="warning.50"
                color="warning.800"
                cursor="pointer"
                onClick={() => {
                  if (assetConfig.supportsExpiryFilter) {
                    setValidFilter("expiring_soon");
                    setCurrentPage(1);
                  }
                }}
              >
                30 天内临期 {statsData.expiring_soon} 项
              </Badge>
            )}
            {Number(statsData.expired || 0) > 0 && (
              <Badge
                px={2.5}
                py={1}
                borderRadius="full"
                fontSize="xs"
                bg="error.50"
                color="error.700"
                cursor="pointer"
                onClick={() => {
                  if (assetConfig.supportsExpiryFilter) {
                    setValidFilter("expired");
                    setCurrentPage(1);
                  }
                }}
              >
                已过期预警 {statsData.expired} 项
              </Badge>
            )}
          </Flex>
        )}
      </PageContent>

      <PageContent py={4}>
        <Flex align="center" justify="space-between" wrap="wrap" gap={3} mb={2}>
          <CommonForm
            formItems={formItems}
            formOptions={{}}
            onChange={handleFormChange}
          />
          {assetConfig.supportsExpiryFilter && (
            <Flex gap={1.5} wrap="wrap" mb={2}>
              {[
                { key: "", label: "全部有效期" },
                { key: "valid", label: "有效" },
                { key: "expiring_soon", label: "30天内临期" },
                { key: "expired", label: "已过期" },
              ].map((opt) => {
                const active = validFilter === opt.key;
                return (
                  <Button
                    key={opt.key || "all"}
                    size="xs"
                    borderRadius="full"
                    variant={active ? "solid" : "outline"}
                    colorScheme={
                      opt.key === "expired"
                        ? "red"
                        : opt.key === "expiring_soon"
                          ? "orange"
                          : "primary"
                    }
                    whiteSpace="nowrap"
                    onClick={() => {
                      setValidFilter(opt.key);
                      setCurrentPage(1);
                    }}
                  >
                    {opt.label}
                  </Button>
                );
              })}
            </Flex>
          )}
        </Flex>

        <Card
          flex={1}
          overflow="hidden"
          shadow="sm"
          borderRadius="xl"
          bg="white"
          border="1px solid"
          borderColor="gray.100"
        >
          <CardBody p={0} display="flex" flexDirection="column" h="full">
            <Flex
              px={4}
              py={3}
              align="center"
              borderBottom="1px solid"
              borderColor="gray.100"
            >
              <Text fontSize="sm" fontWeight="semibold" color="gray.700">
                资产清单
              </Text>
              <Box flex={1} />
              <Text fontSize="xs" color="gray.400" mr={2}>
                共 {totalNum} 条
              </Text>
            </Flex>

            <Box
              flex={1}
              overflow="hidden"
              display="flex"
              flexDirection="column"
            >
              <Box flex={1} overflowY="auto" p={4}>
                {listLoading ? (
                  <Text color="neutral.400" fontSize="sm" py={4}>
                    加载中...
                  </Text>
                ) : listItems.length ? (
                  <SimpleGrid
                    /* auto-fill + 有上限的轨道：条目少时卡片保持固定宽度，不会被拉满整行 */
                    templateColumns="repeat(auto-fill, minmax(min(100%, 280px), 340px))"
                    alignItems="start"
                    justifyContent="start"
                    spacing={4}
                  >
                    {listItems.map((item: any) => {
                      const validityMeta =
                        VALIDITY_META[item.validity_status || ""];
                      const indexMeta =
                        INDEX_META[item.index_status || "pending"] ||
                        INDEX_META.pending;
                      const highlights = extractHighlights(type, item);
                      return (
                        <Card
                          key={item.id}
                          borderRadius="lg"
                          shadow="sm"
                          border="1px solid"
                          borderColor={
                            item.validity_status === "expired"
                              ? "error.200"
                              : "gray.100"
                          }
                          cursor="pointer"
                          transition="box-shadow 0.15s ease, border-color 0.15s ease"
                          _hover={{ shadow: "md", borderColor: "primary.200" }}
                          onClick={() =>
                            router.push(`${detailRoutePrefix}/${item.id}`)
                          }
                        >
                          <CardBody p={4}>
                            <Flex
                              justify="space-between"
                              align="flex-start"
                              gap={2}
                              mb={1.5}
                            >
                              <Text
                                fontWeight="600"
                                fontSize="sm"
                                color="gray.800"
                                noOfLines={2}
                                flex={1}
                              >
                                {item.name}
                              </Text>
                              <Badge
                                colorScheme="blue"
                                variant="subtle"
                                borderRadius="full"
                                px={2}
                                flexShrink={0}
                              >
                                {item.sub_type || item.type_name || item.type}
                              </Badge>
                            </Flex>

                            {/* 状态徽章行：有效期 + 向量索引 + 附件数 */}
                            <Flex wrap="wrap" gap={1.5} mb={2}>
                              {validityMeta && (
                                <Badge
                                  fontSize="10px"
                                  px={2}
                                  py={0.5}
                                  borderRadius="full"
                                  bg={validityMeta.bg}
                                  color={validityMeta.color}
                                >
                                  {validityMeta.label}
                                </Badge>
                              )}
                              <Badge
                                fontSize="10px"
                                px={2}
                                py={0.5}
                                borderRadius="full"
                                bg={indexMeta.bg}
                                color={indexMeta.color}
                              >
                                {indexMeta.label}
                              </Badge>
                              {Number(item.file_count || 0) > 0 && (
                                <Badge
                                  fontSize="10px"
                                  px={2}
                                  py={0.5}
                                  borderRadius="full"
                                  bg="neutral.50"
                                  color="gray.600"
                                >
                                  {item.file_count} 份附件
                                </Badge>
                              )}
                            </Flex>

                            {/* 结构化要点 */}
                            {highlights.length > 0 && (
                              <Box
                                px={2.5}
                                py={1.5}
                                mb={2}
                                borderRadius="md"
                                bg="neutral.50"
                              >
                                {highlights.slice(0, 3).map((line) => (
                                  <Text
                                    key={line}
                                    fontSize="11px"
                                    color="gray.700"
                                    noOfLines={1}
                                  >
                                    {line}
                                  </Text>
                                ))}
                              </Box>
                            )}

                            <Text
                              fontSize="xs"
                              color="gray.500"
                              noOfLines={2}
                              mb={2.5}
                            >
                              {item.description || "暂无业务描述"}
                            </Text>

                            {Array.isArray(item.tags) && item.tags.length > 0 && (
                              <Flex wrap="wrap" gap={1} mb={2.5}>
                                {item.tags.slice(0, 4).map((tg: string) => (
                                  <Badge
                                    key={tg}
                                    fontSize="10px"
                                    variant="outline"
                                    colorScheme="gray"
                                    borderRadius="md"
                                    px={1.5}
                                  >
                                    {tg}
                                  </Badge>
                                ))}
                              </Flex>
                            )}

                            <Flex justify="space-between" align="center">
                              <Text fontSize="xs" color="gray.400">
                                {item.created_time || "-"}
                              </Text>
                              <Flex gap={1}>{itemActions(item)}</Flex>
                            </Flex>
                          </CardBody>
                        </Card>
                      );
                    })}
                  </SimpleGrid>
                ) : (
                  <Text
                    color={listApiError.isError ? "red.500" : "neutral.400"}
                    fontSize="sm"
                    py={4}
                  >
                    {listApiError.isError ? listApiError.message : "暂无数据"}
                  </Text>
                )}
              </Box>
            </Box>

            {pagesCount > 0 && (
              <TableFooter
                total={totalNum}
                pages={pages}
                pagesCount={pagesCount}
                currentPage={currentPage}
                setCurrentPage={setCurrentPage}
                pageSize={pageSize}
                setPageSize={setPageSize}
                handleCurrentPageChange={() => {}}
                hiddenTotal={false}
                hiddenSelect={false}
                hiddenInput={false}
                checkedFilesNum={0}
              />
            )}
          </CardBody>
        </Card>
      </PageContent>

      {/* ======== Add/Edit Modal ======== */}
      <AddEditModal
        isOpen={modalOpen}
        onClose={() => setModalOpen(false)}
        mode={modalMode}
        type={type}
        typeName={typeName}
        assetConfig={assetConfig}
        initial={modalInitial}
        fileAccept={fileAccept}
        uploadHint={uploadHint}
        descPlaceholder={descPlaceholder}
        onSubmit={handleSubmitModal}
        isSubmitting={modalMode === "add" ? addLoading : Boolean(updateLoading)}
      />

      <DeleteConfirmModal
        isOpen={deleteOpen}
        onClose={() => {
          setDeleteOpen(false);
          setDeleteRow(null);
        }}
        title="删除资产"
        description={
          <Text color="#000">
            确认删除“{deleteRow?.name}”？关联附件、OCR 与向量索引将同步清理，此操作不可恢复。
          </Text>
        }
        isLoading={Boolean(deleteLoading)}
        handleConfirm={handleConfirmDelete}
      />
    </PageViewport>
  );
}

/** Add/Edit Modal — 支持动态结构化字段，留空时由 OCR 自动回填 */
function AddEditModal({
  isOpen,
  onClose,
  mode,
  typeName,
  assetConfig,
  initial,
  fileAccept,
  uploadHint,
  descPlaceholder,
  onSubmit,
  isSubmitting,
}: any) {
  const showToast = useCustomToast();
  const [files, setFiles] = useState<File[]>([]);
  const [name, setName] = useState("");
  const [subType, setSubType] = useState("");
  const [description, setDescription] = useState("");
  const [tagsText, setTagsText] = useState("");
  const [validFrom, setValidFrom] = useState("");
  const [validTo, setValidTo] = useState("");
  const [contractAmount, setContractAmount] = useState("");
  const [projectDate, setProjectDate] = useState("");
  const [attrs, setAttrs] = useState<Record<string, string>>({});
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!isOpen) return;
    setFiles([]);
    setName(initial?.name || "");
    setSubType(initial?.sub_type || "");
    setDescription(initial?.description || "");
    setTagsText(Array.isArray(initial?.tags) ? initial.tags.join("，") : "");
    setValidFrom(initial?.valid_from || "");
    setValidTo(initial?.valid_to || "");
    setContractAmount(
      initial?.contract_amount !== undefined && initial?.contract_amount !== null
        ? String(initial.contract_amount)
        : "",
    );
    setProjectDate(initial?.project_date || "");
    const nextAttrs: Record<string, string> = {};
    if (initial?.attrs && typeof initial.attrs === "object") {
      for (const [k, v] of Object.entries(initial.attrs)) {
        nextAttrs[k] = Array.isArray(v) ? v.join("、") : String(v ?? "");
      }
    }
    setAttrs(nextAttrs);
  }, [isOpen, initial]);

  const handlePickFiles = (e: any) => {
    const next = Array.from(e?.target?.files || []) as File[];
    const { ok, msg } = validateFiles(next);
    if (!ok) {
      showToast({ title: msg, status: "error" });
      e.target.value = "";
      return;
    }
    setFiles(next);
    if (!name.trim() && next[0]?.name) {
      setName(next[0].name.replace(/\.[^.]+$/, "").slice(0, 100));
    }
  };

  const handleRemoveFile = (idx: number) =>
    setFiles((prev: File[]) => prev.filter((_, i) => i !== idx));

  const handleConfirm = async () => {
    if (!name.trim()) {
      return showToast({ title: "请输入资产名称", status: "error" });
    }
    if (name.trim().length > 120) {
      return showToast({ title: "名称不能超过 120 个字符", status: "error" });
    }
    if (description && description.length > 2000) {
      return showToast({ title: "描述最多 2000 字", status: "error" });
    }
    if (mode === "add" && assetConfig.requireFileOnCreate && !files.length) {
      return showToast({ title: "请上传至少 1 份证明文件或文档", status: "error" });
    }
    const cleanTags = tagsText
      .split(/[,，;；、\n]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    const cleanAttrs: Record<string, string> = {};
    for (const [k, v] of Object.entries(attrs)) {
      if (String(v || "").trim()) {
        cleanAttrs[k] = String(v).trim();
      }
    }
    await onSubmit({
      files,
      name: name.trim(),
      subType,
      description,
      tags: cleanTags,
      attrs: cleanAttrs,
      validFrom,
      validTo,
      contractAmount,
      projectDate,
    });
  };

  const getFieldValue = (field: any) => {
    switch (field.target) {
      case "valid_from":
        return validFrom;
      case "valid_to":
        return validTo;
      case "contract_amount":
        return contractAmount;
      case "project_date":
        return projectDate;
      default:
        return attrs[field.key] || "";
    }
  };

  const setFieldValue = (field: any, val: string) => {
    switch (field.target) {
      case "valid_from":
        setValidFrom(val);
        break;
      case "valid_to":
        setValidTo(val);
        break;
      case "contract_amount":
        setContractAmount(val);
        break;
      case "project_date":
        setProjectDate(val);
        break;
      default:
        setAttrs((prev) => ({ ...prev, [field.key]: val }));
        break;
    }
  };

  return (
    <Modal
      isOpen={isOpen}
      onClose={onClose}
      isCentered
      returnFocusOnClose={false}
      size="2xl"
      scrollBehavior="inside"
    >
      <ModalOverlay bg="blackAlpha.500" backdropFilter="blur(2px)" />
      <ModalContent borderRadius="2xl">
        <ModalHeader>
          {mode === "add" ? `新增${typeName}` : `编辑${typeName}`}
        </ModalHeader>
        <ModalCloseButton />
        <ModalBody pb={5}>
          {mode === "add" && (
            <FormControl mb={4} isRequired={assetConfig.requireFileOnCreate}>
              <FormLabel fontSize="sm" fontWeight="600">
                附件上传
                {!assetConfig.requireFileOnCreate && (
                  <Text as="span" fontSize="xs" color="gray.500" ml={2}>
                    （可选，支持先建档后在详情页补传扫描件）
                  </Text>
                )}
              </FormLabel>
              <input
                ref={fileInputRef}
                type="file"
                multiple
                accept={fileAccept}
                style={{ display: "none" }}
                onChange={handlePickFiles}
              />
              <Flex
                direction="column"
                align="center"
                justify="center"
                h="8rem"
                border="1px dashed"
                borderColor="blue.200"
                bg="blue.50"
                borderRadius="xl"
                cursor="pointer"
                onClick={() => fileInputRef.current?.click?.()}
                gap={1.5}
              >
                <Flex
                  w="9"
                  h="9"
                  borderRadius="full"
                  align="center"
                  justify="center"
                  bg="white"
                  boxShadow="sm"
                >
                  <Image src="/images/upload.png" alt="upload" boxSize="5" />
                </Flex>
                <Text fontSize="sm" fontWeight="semibold" color="primary.600">
                  点击上传证明文件或扫描件
                </Text>
                <Text fontSize="xs" color="gray.500" px={4} textAlign="center">
                  {uploadHint}
                </Text>
              </Flex>
              {!!files.length && (
                <Box
                  mt={2.5}
                  border="1px solid"
                  borderColor="gray.100"
                  borderRadius="md"
                >
                  {files.map((f: File, idx: number) => (
                    <Flex
                      key={`${f.name}-${idx}`}
                      px={3}
                      py={1.5}
                      align="center"
                      justify="space-between"
                      borderBottom={
                        idx === files.length - 1 ? "none" : "1px solid"
                      }
                      borderColor="gray.100"
                    >
                      <Text fontSize="xs" color="gray.800" noOfLines={1}>
                        {f.name}
                      </Text>
                      <IconButton
                        aria-label="remove"
                        icon={<CloseIcon />}
                        size="xs"
                        variant="ghost"
                        onClick={() => handleRemoveFile(idx)}
                      />
                    </Flex>
                  ))}
                </Box>
              )}
            </FormControl>
          )}

          <SimpleGrid columns={{ base: 1, md: 2 }} spacing={3} mb={3}>
            <FormControl isRequired>
              <FormLabel fontSize="sm" fontWeight="600">
                资产名称
              </FormLabel>
              <Input
                size="sm"
                borderRadius="lg"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="请输入清晰易检索的资产名称"
              />
            </FormControl>

            <FormControl>
              <FormLabel fontSize="sm" fontWeight="600">
                细分类别
              </FormLabel>
              <ThemedSelect
                size="sm"
                w="100%"
                isClearable
                ariaLabel="细分类别"
                placeholder="自动识别或手动选择"
                value={subType}
                options={(assetConfig.subTypes || []).map((st: string) => ({
                  value: st,
                  label: st,
                }))}
                onChange={(next) => setSubType(next)}
              />
            </FormControl>
          </SimpleGrid>

          {/* 分类结构化业务字段（可留空由 OCR 自动回填） */}
          {Array.isArray(assetConfig.fields) && assetConfig.fields.length > 0 && (
            <Box
              p={3}
              mb={3}
              borderRadius="xl"
              bg="neutral.50"
              border="1px solid"
              borderColor="gray.100"
            >
              <Flex justify="space-between" align="center" mb={2.5}>
                <Text fontSize="xs" fontWeight="700" color="gray.700">
                  结构化业务属性
                </Text>
                <Text fontSize="11px" color="gray.500">
                  均可留空，上传附件后系统将自动 OCR 识别并回填
                </Text>
              </Flex>
              <SimpleGrid columns={{ base: 1, md: 2 }} spacing={3}>
                {assetConfig.fields.map((field: any) => (
                  <FormControl key={field.key}>
                    <FormLabel fontSize="xs" color="gray.600" mb={1}>
                      {field.label}
                    </FormLabel>
                    <Input
                      size="sm"
                      bg="white"
                      borderRadius="lg"
                      type={field.inputType || "text"}
                      placeholder={field.placeholder}
                      value={getFieldValue(field)}
                      onChange={(e) => setFieldValue(field, e.target.value)}
                    />
                  </FormControl>
                ))}
              </SimpleGrid>
            </Box>
          )}

          <FormControl mb={3}>
            <FormLabel fontSize="sm" fontWeight="600">
              检索标签（可选，逗号分隔）
            </FormLabel>
            <Input
              size="sm"
              borderRadius="lg"
              value={tagsText}
              onChange={(e) => setTagsText(e.target.value)}
              placeholder="如：ISO27001，智慧水务，高项，CMA"
            />
          </FormControl>

          <FormControl>
            <FormLabel fontSize="sm" fontWeight="600">
              业务描述 / 要点摘要
            </FormLabel>
            <Textarea
              size="sm"
              borderRadius="lg"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder={descPlaceholder}
              resize="vertical"
              maxLength={2000}
            />
            <Flex justify="flex-end">
              <Text fontSize="xs" color="gray.500">
                {(description || "").length}/2000
              </Text>
            </Flex>
          </FormControl>
        </ModalBody>
        <ModalFooter borderTop="1px solid" borderColor="gray.100">
          <Button mr={3} variant="outline" onClick={onClose}>
            取消
          </Button>
          <Button
            colorScheme="primary"
            onClick={handleConfirm}
            isLoading={isSubmitting}
          >
            确认保存
          </Button>
        </ModalFooter>
      </ModalContent>
    </Modal>
  );
}
