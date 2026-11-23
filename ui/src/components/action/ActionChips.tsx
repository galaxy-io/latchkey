import type { FC } from "react";

import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";

import type { Action } from "@/gen/latchkey/v1/common_pb";

import ActionChip from "@/components/action/ActionChip";

interface ActionChipsProps {
  actions: Action[];
}

const ActionChips: FC<ActionChipsProps> = ({ actions }) => (
  <Flex alignItems={AlignItems.CENTER} gap={4} minWidth={0}>
    {[...actions]
      .sort((a, b) => a - b)
      .map((action) => (
        <ActionChip key={action} action={action} />
      ))}
  </Flex>
);

export default ActionChips;
