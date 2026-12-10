"use client";

/* Hallmark · component: ask-markdown-content · genre: modern-minimal · theme: BidEngine deep-sea/gold (preserved tokens)
 * states: default · verdict-go · verdict-caution · verdict-reject · table-status-pills
 */
import React from "react";
import {
  Badge,
  Box,
  Flex,
  HStack,
  Icon,
  Table,
  TableContainer,
  Tbody,
  Td,
  Text,
  Th,
  Thead,
  Tr,
} from "@chakra-ui/react";
import {
  FiAlertTriangle,
  FiCheckCircle,
  FiXCircle,
} from "react-icons/fi";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";

type VerdictTone = "reject" | "caution" | "go";

interface DetectedVerdict {
  tone: VerdictTone;
  label: string;
  summary: string;
}

const VERDICT_META: Record<
  VerdictTone,
  {
    bg: string;
    border: string;
    accent: string;
    badgeBg: string;
    badgeColor: string;
    textColor: string;
    icon: typeof FiCheckCircle;
  }
> = {
  reject: {
    bg: "error.50",
    border: "error.200",
    accent: "error.500",
    badgeBg: "error.600",
    badgeColor: "white",
    textColor: "error.800",
    icon: FiXCircle,
  },
  caution: {
    bg: "gold.50",
    border: "gold.300",
    accent: "gold.500",
    badgeBg: "gold.600",
    badgeColor: "white",
    textColor: "gold.900",
    icon: FiAlertTriangle,
  },
  go: {
    bg: "success.50",
    border: "success.200",
    accent: "success.500",
    badgeBg: "success.600",
    badgeColor: "white",
    textColor: "success.800",
    icon: FiCheckCircle,
  },
};

const VERDICT_PATTERNS: Array<{ tone: VerdictTone; re: RegExp }> = [
  {
    tone: "reject",
    re: /(建议放弃|不建议投标|不推荐投标|建议不投|直接放弃)/,
  },
  {
    tone: "caution",
    re: /(谨慎评估|谨慎投标|谨慎参与|谨慎跟进|有条件参与)/,
  },
  {
    tone: "go",
    re: /(推荐投标|建议投标|建议参与|具备投标条件)/,
  },
];

const CONCLUSION_CONTEXT_RE =
  /(可投性结论|评估结论|评标结论|综合结论|结论建议|Go\/No-Go|总体建议|决策建议)/i;

/**
 * 从 Go/No-Go 评审回复中识别顶部核心可投性结论，生成醒目横幅。
 */
function detectVerdict(content: string): DetectedVerdict | null {
  if (!content || content.length < 16) return null;
  const lines = content
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);

  // 优先检查带“结论/建议”标题或开头前 12 行
  const hasConclusionContext = CONCLUSION_CONTEXT_RE.test(content);
  const scanLines = lines.slice(0, 14);

  for (let i = 0; i < scanLines.length; i += 1) {
    const line = scanLines[i];
    const cleanLine = line
      .replace(/^#+\s*/, "")
      .replace(/\*\*/g, "")
      .replace(/^[-*•]\s*/, "")
      .trim();

    const isLineNearConclusion =
      hasConclusionContext ||
      /结论|建议|评估/.test(cleanLine) ||
      line.includes("**");
    if (!isLineNearConclusion) continue;

    for (const { tone, re } of VERDICT_PATTERNS) {
      const m = cleanLine.match(re);
      if (m) {
        // 提取同一行或下一行作为简短理由
        let summary = cleanLine
          .replace(/^.*?[：:]\s*/, "")
          .trim();
        if (summary === m[1] && i + 1 < scanLines.length) {
          const nextClean = scanLines[i + 1]
            .replace(/^[-*•#]+\s*/, "")
            .replace(/\*\*/g, "")
            .trim();
          if (nextClean && !nextClean.startsWith("|")) {
            summary = nextClean;
          }
        }
        return {
          tone,
          label: m[1],
          summary: summary.length > 140 ? `${summary.slice(0, 140)}…` : summary,
        };
      }
    }
  }
  return null;
}

const INLINE_VERDICT_RE =
  /(建议放弃|不建议投标|不推荐投标|建议不投|直接放弃|谨慎评估|谨慎投标|谨慎参与|谨慎跟进|推荐投标|建议投标|建议参与)/g;

const TABLE_STATUS_RE =
  /(已过期|不达标|不满足|缺口|高风险|风险|满足|达标)/g;

function renderStatusPill(token: string, key: string) {
  let bg = "neutral.100";
  let color = "workbench.text";
  let borderColor = "neutral.200";

  if (
    /建议放弃|不建议投标|不推荐投标|建议不投|直接放弃|已过期|不达标|不满足|缺口|高风险/.test(
      token,
    )
  ) {
    bg = "error.50";
    color = "error.700";
    borderColor = "error.200";
  } else if (/谨慎评估|谨慎投标|谨慎参与|谨慎跟进|风险/.test(token)) {
    bg = "gold.50";
    color = "gold.800";
    borderColor = "gold.300";
  } else if (/推荐投标|建议投标|建议参与|满足|达标/.test(token)) {
    bg = "success.50";
    color = "success.700";
    borderColor = "success.200";
  }

  return (
    <Box
      key={key}
      as="span"
      display="inline-flex"
      alignItems="center"
      px={2}
      py="1px"
      mx="2px"
      borderRadius="6px"
      bg={bg}
      color={color}
      border="1px solid"
      borderColor={borderColor}
      fontWeight="700"
      fontSize="0.92em"
      lineHeight="1.45"
      verticalAlign="baseline"
    >
      {token}
    </Box>
  );
}

function highlightString(
  text: string,
  includeTableStatuses: boolean,
  keyPrefix: string,
): React.ReactNode {
  const re = includeTableStatuses ? new RegExp(`${INLINE_VERDICT_RE.source}|${TABLE_STATUS_RE.source}`, "g") : INLINE_VERDICT_RE;
  const parts = text.split(re).filter((p) => p !== undefined && p !== "");
  if (parts.length <= 1) {
    if (parts.length === 1 && re.test(parts[0])) {
      re.lastIndex = 0;
      return renderStatusPill(parts[0], `${keyPrefix}-0`);
    }
    return text;
  }
  re.lastIndex = 0;
  return parts.map((part, idx) => {
    const isMatch =
      INLINE_VERDICT_RE.test(part) ||
      (includeTableStatuses && TABLE_STATUS_RE.test(part));
    INLINE_VERDICT_RE.lastIndex = 0;
    TABLE_STATUS_RE.lastIndex = 0;
    if (isMatch) {
      return renderStatusPill(part, `${keyPrefix}-${idx}`);
    }
    return <React.Fragment key={`${keyPrefix}-${idx}`}>{part}</React.Fragment>;
  });
}

function highlightNodes(
  children: React.ReactNode,
  includeTableStatuses = false,
  keyPrefix = "h",
): React.ReactNode {
  return React.Children.map(children, (child, idx) => {
    if (typeof child === "string") {
      return highlightString(child, includeTableStatuses, `${keyPrefix}-${idx}`);
    }
    if (React.isValidElement<{ children?: React.ReactNode }>(child)) {
      if (child.props?.children) {
        return React.cloneElement(child, {
          children: highlightNodes(
            child.props.children,
            includeTableStatuses,
            `${keyPrefix}-${idx}`,
          ),
        });
      }
    }
    return child;
  });
}

export function AskMarkdownContent({ content }: { content: string }) {
  const verdict = detectVerdict(content);
  const meta = verdict ? VERDICT_META[verdict.tone] : null;

  return (
    <Box minW={0}>
      {verdict && meta && (
        <Flex
          mb={3.5}
          p={3.5}
          borderRadius="12px"
          bg={meta.bg}
          border="1px solid"
          borderColor={meta.border}
          borderLeftWidth="4px"
          borderLeftColor={meta.accent}
          align="flex-start"
          gap={3}
        >
          <Icon
            as={meta.icon}
            boxSize={5}
            color={meta.accent}
            mt="2px"
            flexShrink={0}
          />
          <Box minW={0} flex={1}>
            <HStack spacing={2} wrap="wrap" mb={1}>
              <Text fontSize="xs" fontWeight="700" color={meta.textColor}>
                可投性评审结论
              </Text>
              <Badge
                bg={meta.badgeBg}
                color={meta.badgeColor}
                borderRadius="full"
                px={2.5}
                py={0.5}
                fontSize="xs"
                fontWeight="700"
                textTransform="none"
              >
                {verdict.label}
              </Badge>
            </HStack>
            {verdict.summary && verdict.summary !== verdict.label && (
              <Text
                fontSize="xs"
                color={meta.textColor}
                lineHeight="1.65"
                overflowWrap="anywhere"
              >
                {verdict.summary}
              </Text>
            )}
          </Box>
        </Flex>
      )}

      <Box
        className="markdown-content"
        minW={0}
        fontSize="sm"
        lineHeight="1.8"
        color="workbench.text"
        sx={{
          "& > *:first-of-type": { marginTop: 0 },
          "& p": { whiteSpace: "pre-wrap", overflowWrap: "anywhere", marginBottom: "0.5rem" },
          "& h1, & h2, & h3, & h4": {
            fontWeight: 760,
            color: "var(--chakra-colors-workbench-text)",
            marginTop: "0.85rem",
            marginBottom: "0.4rem",
            fontStyle: "normal",
          },
          "& ul, & ol": { paddingLeft: "1.25rem", marginBlock: "0.45rem" },
          "& li": { marginBlock: "0.2rem" },
        }}
      >
        <ReactMarkdown
          remarkPlugins={[remarkGfm]}
          components={{
            p: ({ children }) => <Text>{highlightNodes(children, false, "p")}</Text>,
            li: ({ children }) => (
              <Box as="li">{highlightNodes(children, false, "li")}</Box>
            ),
            strong: ({ children }) => (
              <Text as="strong" fontWeight="700">
                {highlightNodes(children, false, "st")}
              </Text>
            ),
            table: ({ children }) => (
              <TableContainer
                mt={3}
                mb={3}
                overflowX="auto"
                border="1px solid"
                borderColor="workbench.line"
                borderRadius="10px"
                bg="white"
              >
                <Table size="sm" variant="simple">
                  {children}
                </Table>
              </TableContainer>
            ),
            thead: ({ children }) => <Thead bg="neutral.50">{children}</Thead>,
            tbody: ({ children }) => <Tbody>{children}</Tbody>,
            tr: ({ children }) => <Tr>{children}</Tr>,
            th: ({ children }) => (
              <Th whiteSpace="normal" minW="100px" color="workbench.text">
                {children}
              </Th>
            ),
            td: ({ children }) => (
              <Td whiteSpace="normal" minW="100px" verticalAlign="top">
                {highlightNodes(children, true, "td")}
              </Td>
            ),
          }}
        >
          {content}
        </ReactMarkdown>
      </Box>
    </Box>
  );
}
