"use client";

/* Hallmark · component: segmented-pills · genre: modern-minimal · theme: deep-sea-workbench (preserved tokens)
 * 清爽无内框线的胶囊分段筛选器：彻底摆脱 Chakra 默认 solid 按钮自带边框与阴影的“盒中套盒”感。
 * states: default · hover · focus-visible · active · selected (light / dark surface)
 */
import { Box, HStack, Text } from "@chakra-ui/react";
import { useReducedMotion } from "framer-motion";

export interface SegmentedPillOption<T extends string | number> {
  key: T;
  label: string;
  count?: number;
  highlightCount?: boolean;
}

export interface SegmentedPillsProps<T extends string | number> {
  options: Array<SegmentedPillOption<T>>;
  value: T;
  // eslint-disable-next-line no-unused-vars
  onChange: (next: T) => void;
  ariaLabel: string;
  surface?: "light" | "dark";
  size?: "sm" | "md";
}

export default function SegmentedPills<T extends string | number>({
  options,
  value,
  onChange,
  ariaLabel,
  surface = "light",
  size = "sm",
}: SegmentedPillsProps<T>) {
  const reducedMotion = useReducedMotion();
  const isDark = surface === "dark";
  const isMd = size === "md";

  return (
    <HStack
      role="group"
      aria-label={ariaLabel}
      spacing={0.5}
      p="3px"
      borderRadius="full"
      bg={isDark ? "whiteAlpha.100" : "workbench.canvas"}
      display="inline-flex"
      flexWrap="wrap"
      sx={{ fontVariantNumeric: "tabular-nums" }}
    >
      {options.map((opt) => {
        const active = opt.key === value;
        const activeBg = isDark ? "white" : "workbench.paper";
        const activeColor = isDark ? "workbench.control" : "workbench.text";
        const inactiveColor = isDark ? "whiteAlpha.800" : "workbench.muted";
        const hoverBg = isDark ? "whiteAlpha.200" : "blackAlpha.50";
        const hoverColor = isDark ? "white" : "workbench.text";

        let countColor = inactiveColor;
        if (opt.highlightCount && (opt.count ?? 0) > 0) {
          countColor = active ? "primary.600" : "primary.500";
        } else if (active) {
          countColor = isDark ? "workbench.muted" : "primary.600";
        }

        return (
          <Box
            key={String(opt.key)}
            as="button"
            type="button"
            aria-pressed={active}
            onClick={() => onChange(opt.key)}
            display="inline-flex"
            alignItems="center"
            justifyContent="center"
            gap={1.5}
            minH={isMd ? "32px" : "28px"}
            px={isMd ? 3.5 : 3}
            borderRadius="full"
            border="none"
            bg={active ? activeBg : "transparent"}
            color={active ? activeColor : inactiveColor}
            fontSize="xs"
            fontWeight={active ? "700" : "500"}
            lineHeight="1"
            whiteSpace="nowrap"
            cursor="pointer"
            boxShadow={
              active && !isDark ? "0 1px 3px rgba(11, 27, 43, 0.10)" : "none"
            }
            transition={
              reducedMotion
                ? "none"
                : "background-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease"
            }
            _hover={{
              bg: active ? activeBg : hoverBg,
              color: active ? activeColor : hoverColor,
            }}
            _active={{
              transform: reducedMotion ? undefined : "scale(0.98)",
            }}
            _focusVisible={{
              outline: "none",
              boxShadow: "0 0 0 2px var(--chakra-colors-gold-500)",
            }}
          >
            <Text as="span">{opt.label}</Text>
            {typeof opt.count === "number" ? (
              <Text
                as="span"
                fontFamily="mono"
                fontSize="11px"
                fontWeight={active ? "700" : "600"}
                color={countColor}
              >
                {opt.count}
              </Text>
            ) : null}
          </Box>
        );
      })}
    </HStack>
  );
}
