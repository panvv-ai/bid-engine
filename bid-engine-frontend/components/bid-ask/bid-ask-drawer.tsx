"use client";

/* Hallmark · component: bid-ask-drawer · genre: modern-minimal · theme: BidEngine deep-sea/gold (preserved tokens)
 * states: default · open · closed · responsive
 */
import React from "react";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerOverlay,
} from "@chakra-ui/react";

import {
  BidAskPanel,
  type BidAskPanelProps,
} from "@/components/bid-ask/bid-ask-panel";

export function BidAskDrawer({
  isOpen,
  onClose,
  ...panelProps
}: {
  isOpen: boolean;
  onClose: () => void;
} & Omit<BidAskPanelProps, "variant" | "onClose">) {
  return (
    <Drawer
      isOpen={isOpen}
      placement="right"
      onClose={onClose}
      size={{ base: "full", md: "xl" }}
    >
      <DrawerOverlay bg="blackAlpha.400" />
      <DrawerContent bg="white" maxW={{ base: "100vw", md: "680px", xl: "760px" }}>
        <DrawerBody p={0} h="100dvh" overflow="hidden">
          <BidAskPanel {...panelProps} variant="drawer" onClose={onClose} />
        </DrawerBody>
      </DrawerContent>
    </Drawer>
  );
}
