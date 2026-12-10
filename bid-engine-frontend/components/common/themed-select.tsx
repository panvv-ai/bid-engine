"use client";

/* Hallmark · component: themed-select · genre: modern-minimal · theme: BidEngine deep-sea/gold
 * 统一全站主题化下拉选择器：替代浏览器原生 <select> / Chakra <Select>，避免系统原生弹层
 * 在跨平台下破坏深海/暖金工作台视觉一致性。
 * states: default · hover · focus-visible · active(open) · selected · disabled · invalid · empty
 * a11y: role=menuitemradio + aria-checked · Esc 关闭 · Portal zIndex=popover 兼容 Modal 嵌套
 */
import React, { useEffect, useRef, useState } from "react";
import {
  Box,
  Button,
  HStack,
  Icon,
  IconButton,
  Menu,
  MenuButton,
  MenuItem,
  MenuList,
  Portal,
  Text,
  useFormControlContext,
  type BoxProps,
  type MenuProps,
} from "@chakra-ui/react";
import { FiCheck, FiChevronDown, FiX } from "react-icons/fi";

export type ThemedSelectOption = {
  value: string;
  label: string;
  /** 可选的次要说明，仅在下拉选项右侧展示 */
  hint?: string;
  isDisabled?: boolean;
};

export type ThemedSelectSize = "xs" | "sm" | "md" | "lg";
export type ThemedSelectAccent = "primary" | "gold";

export interface ThemedSelectProps {
  value: string;
  options: ThemedSelectOption[];
  // eslint-disable-next-line no-unused-vars
  onChange: (next: string) => void;
  placeholder?: string;
  ariaLabel?: string;
  size?: ThemedSelectSize;
  accent?: ThemedSelectAccent;
  isDisabled?: boolean;
  isInvalid?: boolean;
  isClearable?: boolean;
  emptyText?: string;
  leftIcon?: React.ReactNode;
  tabularNums?: boolean;
  placement?: MenuProps["placement"];
  menuMinW?: number;
  menuMaxW?: BoxProps["maxW"];
  w?: BoxProps["w"];
  minW?: BoxProps["minW"];
  maxW?: BoxProps["maxW"];
  h?: BoxProps["h"];
  flex?: BoxProps["flex"];
  flexShrink?: BoxProps["flexShrink"];
  mx?: BoxProps["mx"];
}

const SIZE_CONFIG: Record<
  ThemedSelectSize,
  {
    height: string;
    fontSize: string;
    borderRadius: string;
    pl: number;
    prBase: number;
    prClearable: number;
    chevronSize: number;
    chevronRight: number;
    clearSize: string;
    clearRight: number;
    itemMinH: string;
    itemPx: number;
    itemFontSize: string;
    defaultMenuMinW: number;
  }
> = {
  xs: {
    height: "28px",
    fontSize: "xs",
    borderRadius: "md",
    pl: 2.5,
    prBase: 7,
    prClearable: 13,
    chevronSize: 3.5,
    chevronRight: 2,
    clearSize: "24px",
    clearRight: 6,
    itemMinH: "30px",
    itemPx: 2.5,
    itemFontSize: "xs",
    defaultMenuMinW: 112,
  },
  sm: {
    height: "32px",
    fontSize: "sm",
    borderRadius: "8px",
    pl: 3,
    prBase: 8,
    prClearable: 15,
    chevronSize: 3.5,
    chevronRight: 2.5,
    clearSize: "28px",
    clearRight: 7,
    itemMinH: "34px",
    itemPx: 2.5,
    itemFontSize: "sm",
    defaultMenuMinW: 140,
  },
  md: {
    height: "40px",
    fontSize: "sm",
    borderRadius: "lg",
    pl: 3,
    prBase: 9,
    prClearable: 17,
    chevronSize: 4,
    chevronRight: 3,
    clearSize: "34px",
    clearRight: 7,
    itemMinH: "38px",
    itemPx: 3,
    itemFontSize: "sm",
    defaultMenuMinW: 180,
  },
  lg: {
    height: "44px",
    fontSize: "sm",
    borderRadius: "lg",
    pl: 3.5,
    prBase: 10,
    prClearable: 18,
    chevronSize: 4,
    chevronRight: 3,
    clearSize: "38px",
    clearRight: 7,
    itemMinH: "40px",
    itemPx: 3,
    itemFontSize: "sm",
    defaultMenuMinW: 200,
  },
};

const ACCENT_CONFIG: Record<
  ThemedSelectAccent,
  {
    openBorder: string;
    hoverBorder: string;
    hoverBg: string;
    focusBorder: string;
    focusRing: string;
    selectedBg: string;
    selectedColor: string;
    checkColor: string;
    clearHoverColor: string;
    clearHoverBg: string;
  }
> = {
  primary: {
    openBorder: "primary.400",
    hoverBorder: "primary.300",
    hoverBg: "primary.50",
    focusBorder: "primary.500",
    focusRing: "0 0 0 2px var(--chakra-colors-primary-200)",
    selectedBg: "primary.50",
    selectedColor: "primary.700",
    checkColor: "primary.600",
    clearHoverColor: "primary.600",
    clearHoverBg: "primary.100",
  },
  gold: {
    openBorder: "gold.400",
    hoverBorder: "gold.300",
    hoverBg: "gold.50",
    focusBorder: "gold.400",
    focusRing: "0 0 0 2px var(--chakra-colors-gold-200)",
    selectedBg: "gold.50",
    selectedColor: "gold.800",
    checkColor: "gold.600",
    clearHoverColor: "gold.700",
    clearHoverBg: "gold.100",
  },
};

export default function ThemedSelect({
  value,
  options,
  onChange,
  placeholder = "请选择",
  ariaLabel,
  size = "md",
  accent = "primary",
  isDisabled = false,
  isInvalid = false,
  isClearable = false,
  emptyText = "暂无可选项",
  leftIcon,
  tabularNums = false,
  placement = "bottom-start",
  menuMinW,
  menuMaxW = { base: "92vw", md: "26rem" },
  w = "100%",
  minW,
  maxW,
  h,
  flex,
  flexShrink,
  mx,
}: ThemedSelectProps) {
  const formControl = useFormControlContext();
  const resolvedDisabled = isDisabled || Boolean(formControl?.isDisabled);
  const resolvedInvalid = isInvalid || Boolean(formControl?.isInvalid);

  const [isOpen, setIsOpen] = useState(false);
  const [menuWidth, setMenuWidth] = useState(0);
  const triggerRef = useRef<HTMLButtonElement>(null);

  const cfg = SIZE_CONFIG[size];
  const tone = ACCENT_CONFIG[accent];
  const resolvedHeight = h || cfg.height;

  useEffect(() => {
    if (!isOpen || !triggerRef.current) return;
    setMenuWidth(triggerRef.current.offsetWidth);
  }, [isOpen]);

  const selected = options.find((item) => item.value === value);
  const hasSelected = Boolean(selected);
  const canClear = Boolean(
    isClearable && hasSelected && value !== "" && !resolvedDisabled,
  );
  const showMuted = !hasSelected;

  let borderColor = "workbench.line";
  if (resolvedInvalid) {
    borderColor = "error.400";
  } else if (isOpen) {
    borderColor = tone.openBorder;
  }

  const computedMenuMinW = Math.max(menuWidth, menuMinW ?? cfg.defaultMenuMinW);

  return (
    <Menu
      placement={placement}
      isLazy
      autoSelect={false}
      closeOnSelect
      isOpen={isOpen}
      onOpen={() => {
        if (!resolvedDisabled) setIsOpen(true);
      }}
      onClose={() => setIsOpen(false)}
    >
      <Box
        position="relative"
        w={w}
        minW={minW}
        maxW={maxW}
        flex={flex}
        flexShrink={flexShrink}
        mx={mx}
      >
        <MenuButton
          ref={triggerRef}
          as={Button}
          type="button"
          id={formControl?.id}
          aria-label={ariaLabel}
          aria-invalid={resolvedInvalid || undefined}
          isDisabled={resolvedDisabled}
          h={resolvedHeight}
          minH={resolvedHeight}
          w="100%"
          pl={cfg.pl}
          pr={canClear ? cfg.prClearable : cfg.prBase}
          variant="outline"
          bg="workbench.paper"
          borderWidth="1px"
          borderColor={borderColor}
          borderRadius={cfg.borderRadius}
          fontWeight="500"
          fontSize={cfg.fontSize}
          lineHeight="1.2"
          justifyContent="flex-start"
          color={showMuted ? "workbench.muted" : "workbench.text"}
          boxShadow={isOpen ? tone.focusRing : "none"}
          transition="border-color .15s ease, background-color .15s ease, box-shadow .15s ease"
          _hover={{
            borderColor: resolvedInvalid ? "error.500" : tone.hoverBorder,
            bg: tone.hoverBg,
          }}
          _active={{ bg: tone.hoverBg }}
          _focusVisible={{
            borderColor: resolvedInvalid ? "error.500" : tone.focusBorder,
            boxShadow: resolvedInvalid
              ? "0 0 0 2px var(--chakra-colors-error-200)"
              : tone.focusRing,
            outline: "none",
          }}
          _disabled={{
            bg: "neutral.50",
            color: "neutral.400",
            borderColor: "neutral.100",
            opacity: 1,
            cursor: "not-allowed",
          }}
          sx={{
            ...(tabularNums ? { fontVariantNumeric: "tabular-nums" } : {}),
            "@media (prefers-reduced-motion: reduce)": { transition: "none" },
          }}
        >
          <HStack spacing={1.5} w="100%" minW={0}>
            {leftIcon ? (
              <Box
                as="span"
                display="inline-flex"
                alignItems="center"
                color="workbench.muted"
                flexShrink={0}
              >
                {leftIcon}
              </Box>
            ) : null}
            <Text
              as="span"
              noOfLines={1}
              textAlign="left"
              display="block"
              w="100%"
              minW={0}
            >
              {selected?.label || placeholder}
            </Text>
          </HStack>
        </MenuButton>

        {canClear ? (
          <IconButton
            type="button"
            aria-label="清空选择"
            icon={<FiX aria-hidden size={12} />}
            position="absolute"
            top="50%"
            right={cfg.clearRight}
            transform="translateY(-50%)"
            zIndex={1}
            h={cfg.clearSize}
            minW={cfg.clearSize}
            w={cfg.clearSize}
            variant="ghost"
            color="workbench.muted"
            borderRadius="full"
            _hover={{ color: tone.clearHoverColor, bg: tone.clearHoverBg }}
            _active={{ bg: tone.clearHoverBg }}
            _focusVisible={{
              boxShadow: tone.focusRing,
              outline: "none",
            }}
            onClick={(e) => {
              e.stopPropagation();
              onChange("");
            }}
          />
        ) : null}

        <Icon
          as={FiChevronDown}
          aria-hidden
          pointerEvents="none"
          position="absolute"
          top="50%"
          right={cfg.chevronRight}
          boxSize={cfg.chevronSize}
          color={isOpen ? tone.checkColor : "workbench.muted"}
          transition="transform .18s cubic-bezier(0.16,1,0.3,1), color .15s ease"
          transform={
            isOpen ? "translateY(-50%) rotate(180deg)" : "translateY(-50%)"
          }
          sx={{
            ...(tabularNums ? { fontVariantNumeric: "tabular-nums" } : {}),
            "@media (prefers-reduced-motion: reduce)": { transition: "none" },
          }}
        />
      </Box>

      <Portal>
        <MenuList
          minW={`${computedMenuMinW}px`}
          maxW={menuMaxW}
          maxH="18rem"
          overflowY="auto"
          px={1.5}
          py={1.5}
          bg="workbench.paper"
          borderRadius="12px"
          border="1px solid"
          borderColor="workbench.line"
          boxShadow="0 16px 40px rgba(11, 27, 43, 0.14)"
          zIndex="popover"
        >
          {options.length === 0 ? (
            <Box px={3} py={2}>
              <Text fontSize={cfg.itemFontSize} color="workbench.muted">
                {emptyText}
              </Text>
            </Box>
          ) : (
            options.map((item) => {
              const isSelected = item.value === value;
              return (
                <MenuItem
                  key={item.value}
                  role="menuitemradio"
                  aria-checked={isSelected}
                  isDisabled={item.isDisabled}
                  minH={cfg.itemMinH}
                  px={cfg.itemPx}
                  py={1.5}
                  borderRadius="8px"
                  fontSize={cfg.itemFontSize}
                  sx={
                    tabularNums
                      ? { fontVariantNumeric: "tabular-nums" }
                      : undefined
                  }
                  color={isSelected ? tone.selectedColor : "workbench.text"}
                  fontWeight={isSelected ? "650" : "500"}
                  bg={isSelected ? tone.selectedBg : "transparent"}
                  _hover={{ bg: tone.hoverBg }}
                  _focus={{ bg: tone.hoverBg }}
                  _disabled={{ opacity: 0.45, cursor: "not-allowed" }}
                  onClick={() => onChange(item.value)}
                >
                  <HStack spacing={2} w="100%" justify="space-between">
                    <HStack spacing={2} minW={0}>
                      <Icon
                        as={FiCheck}
                        boxSize={size === "xs" ? 3.5 : 4}
                        color={tone.checkColor}
                        opacity={isSelected ? 1 : 0}
                        flexShrink={0}
                        aria-hidden
                      />
                      <Text as="span" noOfLines={1}>
                        {item.label}
                      </Text>
                    </HStack>
                    {item.hint ? (
                      <Text
                        as="span"
                        fontSize="xs"
                        color="workbench.muted"
                        noOfLines={1}
                        flexShrink={0}
                      >
                        {item.hint}
                      </Text>
                    ) : null}
                  </HStack>
                </MenuItem>
              );
            })
          )}
        </MenuList>
      </Portal>
    </Menu>
  );
}
