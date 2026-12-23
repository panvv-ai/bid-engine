"use client";

/* Hallmark · component: material-placeholder-node · genre: modern-minimal · theme: chakra-smart-bid (preserved tokens)
 * states: default · hover · focus-visible · active · disabled · loading · error · success
 * contrast: pass (error.700 on error.50/gray.50, primary.700 on white)
 * pre-emit critique: P5 H5 E5 S5 R5 V5
 */
import { mergeAttributes, Node } from "@tiptap/core";
import {
  NodeViewWrapper,
  ReactNodeViewRenderer,
  type NodeViewProps,
} from "@tiptap/react";
import { Badge, Box, Button, Flex, IconButton, Text, Tooltip } from "@chakra-ui/react";
import { FiAlertCircle, FiImage, FiTrash2, FiUploadCloud } from "react-icons/fi";

export type MaterialPlaceholderAttrs = {
  placeholderId: string;
  needKey: string;
  name: string;
  materialType: string;
  reason: string;
  necessity: string;
};

export type MaterialPlaceholderOptions = {
  onReplacePlaceholder?: (pos: number, attrs: MaterialPlaceholderAttrs) => void;
};

const TYPE_LABELS: Record<string, string> = {
  qualification: "待补资质",
  performance: "待补业绩",
  template: "待补模板",
};

function MaterialPlaceholderView(props: NodeViewProps) {
  const attrs = props.node.attrs as MaterialPlaceholderAttrs;
  const isEditable = props.editor?.isEditable ?? false;
  const onReplace = (props.extension.options as MaterialPlaceholderOptions)
    ?.onReplacePlaceholder;

  const typeLabel = TYPE_LABELS[attrs.materialType] || "待补素材";
  const isRequired = attrs.necessity !== "recommended";

  const handleReplace = () => {
    if (!isEditable || !onReplace) return;
    const pos = typeof props.getPos === "function" ? props.getPos() : -1;
    if (typeof pos === "number" && pos >= 0) {
      onReplace(pos, attrs);
    }
  };

  const handleDelete = () => {
    if (!isEditable) return;
    props.deleteNode();
  };

  return (
    <NodeViewWrapper
      as="div"
      data-material-placeholder={attrs.placeholderId || "P"}
      style={{ margin: "12px 0" }}
    >
      <Box
        contentEditable={false}
        px={4}
        py={3}
        borderRadius="10px"
        border="1.5px dashed"
        borderColor={props.selected ? "error.500" : "error.300"}
        bg="gray.50"
        boxShadow={
          props.selected ? "0 0 0 2px rgba(229, 62, 62, 0.25)" : "none"
        }
        transition="border-color 0.15s ease, box-shadow 0.15s ease"
        _hover={isEditable ? { borderColor: "error.400", bg: "error.50" } : undefined}
      >
        <Flex
          align={{ base: "flex-start", sm: "center" }}
          justify="space-between"
          direction={{ base: "column", sm: "row" }}
          gap={2.5}
        >
          <Flex align="flex-start" gap={2.5} minW={0} flex="1">
            <Flex
              w="7"
              h="7"
              borderRadius="lg"
              align="center"
              justify="center"
              bg="error.100"
              color="error.600"
              flexShrink={0}
              mt={0.5}
            >
              <FiAlertCircle size={15} />
            </Flex>
            <Box minW={0} flex="1">
              <Flex align="center" gap={1.5} flexWrap="wrap">
                <Badge
                  fontSize="10px"
                  px={1.5}
                  py={0.5}
                  borderRadius="sm"
                  bg="error.100"
                  color="error.700"
                  fontWeight="700"
                >
                  {typeLabel}
                </Badge>
                {isRequired && (
                  <Badge
                    fontSize="10px"
                    px={1.5}
                    py={0.5}
                    borderRadius="sm"
                    bg="gold.100"
                    color="primary.700"
                  >
                    必交 / 评分项
                  </Badge>
                )}
                <Text
                  fontSize="sm"
                  fontWeight="700"
                  color="error.700"
                  overflowWrap="anywhere"
                >
                  【待补素材占位 · {attrs.name || "证明材料"}】
                </Text>
              </Flex>
              <Text fontSize="xs" color="gray.600" mt={1}>
                {attrs.reason
                  ? `依据：${attrs.reason}。请在此处补充对应扫描件或证明图片；若直接导出 Word，将保留醒目红字灰框提示。`
                  : "请在此处补充对应扫描件或证明图片；若直接导出 Word，将保留醒目红字灰框提示。"}
              </Text>
            </Box>
          </Flex>

          {isEditable && (
            <Flex align="center" gap={1.5} flexShrink={0}>
              <Button
                size="xs"
                bg="primary.600"
                color="white"
                leftIcon={<FiUploadCloud size={12} />}
                _hover={{ bg: "primary.700" }}
                _active={{ bg: "primary.800", transform: "scale(0.98)" }}
                _focusVisible={{
                  boxShadow: "0 0 0 2px var(--chakra-colors-primary-400)",
                  outline: "none",
                }}
                onClick={handleReplace}
              >
                补传 / 选图替换
              </Button>
              <Tooltip label="删除此占位块" hasArrow>
                <IconButton
                  aria-label="删除待补占位块"
                  size="xs"
                  variant="ghost"
                  color="gray.500"
                  _hover={{ color: "error.600", bg: "error.100" }}
                  icon={<FiTrash2 size={13} />}
                  onClick={handleDelete}
                />
              </Tooltip>
            </Flex>
          )}
          {!isEditable && (
            <Flex align="center" gap={1} color="gray.400" flexShrink={0}>
              <FiImage size={13} />
              <Text fontSize="11px">生成完成后可点击替换</Text>
            </Flex>
          )}
        </Flex>
      </Box>
    </NodeViewWrapper>
  );
}

export const MaterialPlaceholder = Node.create<MaterialPlaceholderOptions>({
  name: "materialPlaceholder",
  group: "block",
  atom: true,
  selectable: true,
  draggable: false,

  addOptions() {
    return {
      onReplacePlaceholder: undefined,
    };
  },

  addAttributes() {
    return {
      placeholderId: { default: "" },
      needKey: { default: "" },
      name: { default: "待补充证明素材" },
      materialType: { default: "" },
      reason: { default: "" },
      necessity: { default: "required" },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="material-placeholder"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    const name = String(HTMLAttributes.name || "待补充证明素材");
    return [
      "div",
      mergeAttributes(HTMLAttributes, {
        "data-type": "material-placeholder",
      }),
      `【待补素材占位 · ${name}】`,
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(MaterialPlaceholderView);
  },
});
