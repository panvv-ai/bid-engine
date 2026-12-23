"use client";

/* Hallmark · component: quick-material-modal · genre: modern-minimal · theme: chakra-smart-bid (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (primary.700 on white/primary.50, white on primary.600, error.700 on error.50)
 * pre-emit critique: P5 H5 E5 S5 R5 V4
 */
import { useCallback, useEffect, useRef, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Flex,
  FormControl,
  FormLabel,
  IconButton,
  Input,
  Modal,
  ModalBody,
  ModalCloseButton,
  ModalContent,
  ModalFooter,
  ModalHeader,
  ModalOverlay,
  Radio,
  RadioGroup,
  Spinner,
  Stack,
  Tab,
  TabList,
  TabPanel,
  TabPanels,
  Tabs,
  Text,
  Textarea,
} from "@chakra-ui/react";
import {
  FiCheck,
  FiFile,
  FiFolder,
  FiSearch,
  FiTrash2,
  FiUploadCloud,
} from "react-icons/fi";
import {
  fetchLibraryMaterialImages,
  quickUploadMaterial,
  searchLibraryMaterials,
  type LibraryMaterialOption,
  type QuickMaterialType,
  type QuickUploadedImage,
} from "@/service/bid-gen";

export type QuickMaterialSelection = {
  materialType: QuickMaterialType;
  materialId: number;
  name: string;
  images: QuickUploadedImage[];
  source: "uploaded" | "library";
};

type Props = {
  isOpen: boolean;
  defaultTab?: "upload" | "library";
  suggestedName?: string;
  suggestedType?: string;
  reason?: string;
  /** 编辑器内替换占位块时为 true，选用已有素材后会自动拉取图片附件 */
  requireImages?: boolean;
  onClose: () => void;
  onComplete: (result: QuickMaterialSelection) => void;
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

function normalizeType(raw?: string): QuickMaterialType {
  const v = raw?.trim().toLowerCase();
  if (v === "performance" || v === "personnel" || v === "product") {
    return v;
  }
  return "qualification";
}

export default function QuickMaterialModal({
  isOpen,
  defaultTab = "upload",
  suggestedName = "",
  suggestedType = "qualification",
  reason = "",
  requireImages = false,
  onClose,
  onComplete,
}: Props) {
  const [tabIndex, setTabIndex] = useState(defaultTab === "library" ? 1 : 0);
  const [materialType, setMaterialType] = useState<QuickMaterialType>(
    normalizeType(suggestedType),
  );
  const [name, setName] = useState(suggestedName);
  const [description, setDescription] = useState("");
  const [files, setFiles] = useState<File[]>([]);
  const [uploading, setUploading] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // 素材库选择 Tab 状态
  const [libType, setLibType] = useState<QuickMaterialType>(
    normalizeType(suggestedType),
  );
  const [keyword, setKeyword] = useState("");
  const [libLoading, setLibLoading] = useState(false);
  const [libItems, setLibItems] = useState<LibraryMaterialOption[]>([]);
  const [pickingId, setPickingId] = useState<number | null>(null);

  useEffect(() => {
    if (!isOpen) return;
    const norm = normalizeType(suggestedType);
    setTabIndex(defaultTab === "library" ? 1 : 0);
    setMaterialType(norm);
    setLibType(norm);
    setName(suggestedName || "");
    setDescription("");
    setFiles([]);
    setErrorMsg(null);
    setKeyword("");
    setPickingId(null);
  }, [isOpen, defaultTab, suggestedName, suggestedType]);

  const loadLibrary = useCallback(
    async (type: QuickMaterialType, kw: string) => {
      setLibLoading(true);
      try {
        const list = await searchLibraryMaterials(type, kw);
        setLibItems(list);
      } finally {
        setLibLoading(false);
      }
    },
    [],
  );

  useEffect(() => {
    if (!isOpen || tabIndex !== 1) return;
    void loadLibrary(libType, keyword);
  }, [isOpen, tabIndex, libType, keyword, loadLibrary]);

  const handlePickFiles = (e: React.ChangeEvent<HTMLInputElement>) => {
    const picked = Array.from(e.target.files || []);
    if (picked.length === 0) return;
    setFiles((prev) => [...prev, ...picked].slice(0, 5));
    setErrorMsg(null);
    e.target.value = "";
  };

  const handleUploadSubmit = async () => {
    if (!name.trim()) {
      setErrorMsg("请填写素材名称");
      return;
    }
    if (files.length === 0) {
      setErrorMsg("请至少选择 1 个证明文件（JPG / PNG / PDF）");
      return;
    }
    setUploading(true);
    setErrorMsg(null);
    try {
      const res = await quickUploadMaterial({
        materialType,
        name: name.trim(),
        description: description.trim(),
        files,
      });
      onComplete({
        materialType: res.materialType,
        materialId: res.id,
        name: res.name,
        images: res.images,
        source: "uploaded",
      });
      onClose();
    } catch (err: any) {
      setErrorMsg(err?.message || "上传素材失败，请重试");
    } finally {
      setUploading(false);
    }
  };

  const handlePickLibraryItem = async (item: LibraryMaterialOption) => {
    setPickingId(item.id);
    setErrorMsg(null);
    try {
      let images: QuickUploadedImage[] = [];
      if (requireImages) {
        images = await fetchLibraryMaterialImages(item.materialType, item.id);
        if (images.length === 0) {
          setErrorMsg("该素材暂无可直接插入的图片附件，请选择带图片的素材或直接补传图片");
          setPickingId(null);
          return;
        }
      }
      onComplete({
        materialType: item.materialType,
        materialId: item.id,
        name: item.name,
        images,
        source: "library",
      });
      onClose();
    } catch {
      setErrorMsg("读取素材详情失败，请重试");
    } finally {
      setPickingId(null);
    }
  };

  return (
    <Modal
      isOpen={isOpen}
      onClose={() => {
        if (!uploading && pickingId === null) onClose();
      }}
      isCentered
      size="lg"
    >
      <ModalOverlay bg="blackAlpha.500" backdropFilter="blur(2px)" />
      <ModalContent borderRadius="xl" overflow="hidden">
        <ModalHeader
          bg="workbench.control"
          color="workbench.paper"
          py={3.5}
          fontSize="md"
          fontWeight="700"
        >
          补充或选用企业素材
        </ModalHeader>
        <ModalCloseButton color="workbench.paper" isDisabled={uploading} />

        <ModalBody pt={4} pb={3}>
          {reason && (
            <Box
              mb={3}
              px={3}
              py={2}
              borderRadius="lg"
              bg="gold.50"
              border="1px solid"
              borderColor="gold.200"
            >
              <Text fontSize="xs" fontWeight="600" color="primary.700">
                招标要求依据：{reason}
              </Text>
            </Box>
          )}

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

          <Tabs
            index={tabIndex}
            onChange={(i) => {
              setTabIndex(i);
              setErrorMsg(null);
            }}
            variant="soft-rounded"
            colorScheme="primary"
            size="sm"
          >
            <TabList mb={3} gap={2}>
              <Tab
                borderRadius="lg"
                fontWeight="600"
                _selected={{ bg: "primary.600", color: "white" }}
              >
                <Flex align="center" gap={1.5}>
                  <FiUploadCloud size={14} />
                  <span>现场补传到素材库</span>
                </Flex>
              </Tab>
              <Tab
                borderRadius="lg"
                fontWeight="600"
                _selected={{ bg: "primary.600", color: "white" }}
              >
                <Flex align="center" gap={1.5}>
                  <FiFolder size={14} />
                  <span>从现有素材库选用</span>
                </Flex>
              </Tab>
            </TabList>

            <TabPanels>
              {/* Tab 1: 现场补传 */}
              <TabPanel p={0}>
                <Stack spacing={3}>
                  <FormControl>
                    <FormLabel fontSize="xs" fontWeight="600" color="gray.700" mb={1}>
                      素材分类
                    </FormLabel>
                    <RadioGroup
                      value={materialType}
                      onChange={(v) => setMaterialType(v as QuickMaterialType)}
                      isDisabled={uploading}
                    >
                      <Flex wrap="wrap" gap={4}>
                        <Radio value="qualification" size="sm" colorScheme="primary">
                          <Text fontSize="xs">企业资质 / 证书</Text>
                        </Radio>
                        <Radio value="performance" size="sm" colorScheme="primary">
                          <Text fontSize="xs">企业业绩</Text>
                        </Radio>
                        <Radio value="personnel" size="sm" colorScheme="primary">
                          <Text fontSize="xs">核心人员</Text>
                        </Radio>
                        <Radio value="product" size="sm" colorScheme="primary">
                          <Text fontSize="xs">产品与知产</Text>
                        </Radio>
                      </Flex>
                    </RadioGroup>
                  </FormControl>

                  <FormControl isRequired>
                    <FormLabel fontSize="xs" fontWeight="600" color="gray.700" mb={1}>
                      素材名称
                    </FormLabel>
                    <Input
                      size="sm"
                      placeholder="例如：ISO27001 信息安全管理体系认证证书"
                      value={name}
                      isDisabled={uploading}
                      sx={inputSx}
                      onChange={(e) => setName(e.target.value)}
                    />
                  </FormControl>

                  <FormControl>
                    <FormLabel fontSize="xs" fontWeight="600" color="gray.700" mb={1}>
                      关键信息说明（可选，有助于 AI 精准引用）
                    </FormLabel>
                    <Textarea
                      size="xs"
                      rows={2}
                      resize="none"
                      placeholder={
                        materialType === "performance"
                          ? "例如：业主单位、合同金额（万元）、完工时间等"
                          : materialType === "personnel"
                            ? "例如：姓名、拟任岗位、职称/执业资格、社保年限等"
                            : materialType === "product"
                              ? "例如：品牌型号、软著/专利号、CMA检测报告编号及有效期等"
                              : "例如：证书编号、有效期至、发证机关等"
                      }
                      value={description}
                      isDisabled={uploading}
                      sx={inputSx}
                      onChange={(e) => setDescription(e.target.value)}
                    />
                  </FormControl>

                  <FormControl isRequired>
                    <FormLabel fontSize="xs" fontWeight="600" color="gray.700" mb={1}>
                      证明文件（支持 JPG / PNG / PDF，最多 5 个，上传后同步写入索引）
                    </FormLabel>
                    <Input
                      ref={fileInputRef}
                      type="file"
                      multiple
                      accept=".jpg,.jpeg,.png,.pdf"
                      display="none"
                      onChange={handlePickFiles}
                    />
                    <Box
                      border="1px dashed"
                      borderColor="primary.300"
                      borderRadius="lg"
                      p={4}
                      bg="primary.50"
                      textAlign="center"
                      cursor={uploading ? "not-allowed" : "pointer"}
                      transition="background-color 0.15s ease, border-color 0.15s ease"
                      _hover={uploading ? undefined : { bg: "primary.100", borderColor: "primary.500" }}
                      onClick={() => {
                        if (!uploading) fileInputRef.current?.click();
                      }}
                    >
                      <Flex direction="column" align="center" gap={1}>
                        <Box color="primary.600">
                          <FiUploadCloud size={22} />
                        </Box>
                        <Text fontSize="xs" fontWeight="600" color="primary.700">
                          点击选择证书扫描件或业绩合同截图
                        </Text>
                        <Text fontSize="11px" color="gray.500">
                          上传完成后将自动入库并同步至检索索引，后续章节也可复用
                        </Text>
                      </Flex>
                    </Box>

                    {files.length > 0 && (
                      <Stack spacing={1.5} mt={2}>
                        {files.map((f, idx) => (
                          <Flex
                            key={`${f.name}-${idx}`}
                            align="center"
                            justify="space-between"
                            px={2.5}
                            py={1.5}
                            borderRadius="md"
                            border="1px solid"
                            borderColor="gray.200"
                            bg="white"
                          >
                            <Flex align="center" gap={2} minW={0}>
                              <FiFile size={13} color="var(--chakra-colors-primary-600)" />
                              <Text fontSize="xs" color="gray.700" noOfLines={1}>
                                {f.name}
                              </Text>
                            </Flex>
                            <IconButton
                              aria-label="移除文件"
                              size="xs"
                              variant="ghost"
                              color="gray.400"
                              _hover={{ color: "error.500", bg: "error.50" }}
                              icon={<FiTrash2 size={12} />}
                              isDisabled={uploading}
                              onClick={() =>
                                setFiles((prev) => prev.filter((_, i) => i !== idx))
                              }
                            />
                          </Flex>
                        ))}
                      </Stack>
                    )}
                  </FormControl>
                </Stack>
              </TabPanel>

              {/* Tab 2: 从现有素材库选用 */}
              <TabPanel p={0}>
                <Flex gap={2} mb={3} align="center" flexWrap="wrap">
                  {(
                    [
                      { key: "qualification", label: "企业资质" },
                      { key: "performance", label: "企业业绩" },
                      { key: "personnel", label: "核心人员" },
                      { key: "product", label: "产品与知产" },
                    ] as Array<{ key: QuickMaterialType; label: string }>
                  ).map((cat) => (
                    <Button
                      key={cat.key}
                      size="xs"
                      variant={libType === cat.key ? "solid" : "outline"}
                      colorScheme="primary"
                      whiteSpace="nowrap"
                      onClick={() => setLibType(cat.key)}
                    >
                      {cat.label}
                    </Button>
                  ))}
                  <Flex flex="1" minW="160px" align="center" position="relative">
                    <Input
                      size="xs"
                      pl={7}
                      placeholder="输入关键词搜索素材名称…"
                      value={keyword}
                      sx={inputSx}
                      onChange={(e) => setKeyword(e.target.value)}
                    />
                    <Box
                      position="absolute"
                      left={2}
                      color="gray.400"
                      pointerEvents="none"
                    >
                      <FiSearch size={12} />
                    </Box>
                  </Flex>
                </Flex>

                <Box
                  maxH="260px"
                  overflowY="auto"
                  border="1px solid"
                  borderColor="gray.200"
                  borderRadius="lg"
                  bg="gray.50"
                  p={2}
                >
                  {libLoading ? (
                    <Flex align="center" justify="center" py={8} gap={2}>
                      <Spinner size="sm" color="primary.500" />
                      <Text fontSize="xs" color="gray.500">
                        正在加载素材库…
                      </Text>
                    </Flex>
                  ) : libItems.length === 0 ? (
                    <Flex direction="column" align="center" py={8} gap={1}>
                      <Text fontSize="xs" color="gray.500">
                        暂无匹配的{libType === "performance" ? "业绩" : "资质"}素材
                      </Text>
                      <Button
                        size="xs"
                        variant="link"
                        color="primary.600"
                        onClick={() => setTabIndex(0)}
                      >
                        去“现场补传到素材库”上传
                      </Button>
                    </Flex>
                  ) : (
                    <Stack spacing={1.5}>
                      {libItems.map((item) => (
                        <Flex
                          key={`${item.materialType}:${item.id}`}
                          align="center"
                          justify="space-between"
                          gap={2}
                          px={3}
                          py={2}
                          borderRadius="md"
                          bg="white"
                          border="1px solid"
                          borderColor="gray.200"
                          transition="border-color 0.15s ease"
                          _hover={{ borderColor: "primary.400" }}
                        >
                          <Box minW={0} flex="1">
                            <Flex align="center" gap={1.5}>
                              <Badge
                                fontSize="10px"
                                px={1.5}
                                borderRadius="sm"
                                bg="primary.50"
                                color="primary.700"
                              >
                                {item.materialType === "performance" ? "业绩" : "资质"}
                              </Badge>
                              <Text
                                fontSize="xs"
                                fontWeight="600"
                                color="gray.800"
                                noOfLines={1}
                              >
                                {item.name}
                              </Text>
                            </Flex>
                            {item.description && (
                              <Text fontSize="11px" color="gray.500" noOfLines={1} mt={0.5}>
                                {item.description}
                              </Text>
                            )}
                          </Box>
                          <Button
                            size="xs"
                            colorScheme="primary"
                            leftIcon={<FiCheck size={12} />}
                            isLoading={pickingId === item.id}
                            isDisabled={pickingId !== null && pickingId !== item.id}
                            onClick={() => void handlePickLibraryItem(item)}
                          >
                            选用
                          </Button>
                        </Flex>
                      ))}
                    </Stack>
                  )}
                </Box>
              </TabPanel>
            </TabPanels>
          </Tabs>
        </ModalBody>

        <ModalFooter borderTop="1px solid" borderColor="gray.100" py={2.5} gap={2}>
          <Button
            size="sm"
            variant="ghost"
            onClick={onClose}
            isDisabled={uploading || pickingId !== null}
          >
            取消
          </Button>
          {tabIndex === 0 && (
            <Button
              size="sm"
              bg="primary.600"
              color="white"
              _hover={{ bg: "primary.700" }}
              _active={{ bg: "primary.800", transform: "scale(0.98)" }}
              isLoading={uploading}
              loadingText="上传并入库索引中…"
              onClick={() => void handleUploadSubmit()}
            >
              上传并选用
            </Button>
          )}
        </ModalFooter>
      </ModalContent>
    </Modal>
  );
}
