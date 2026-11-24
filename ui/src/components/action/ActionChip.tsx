import type { FC } from "react";

import Chip, { ChipSize } from "@galaxy-io/dls/chips/Chip";

import type { Action } from "@/gen/latchkey/v1/common_pb";

import { ACTION_TO_COLOR_MAP, ACTION_TO_LABEL_MAP } from "@/components/action/constants";

interface ActionChipProps {
  action: Action;
}

const ActionChip: FC<ActionChipProps> = ({ action }) => {
  const color = ACTION_TO_COLOR_MAP[action];
  return color ? (
    <Chip label={ACTION_TO_LABEL_MAP[action]} size={ChipSize.SMALL} isPill color={color} />
  ) : (
    <Chip label={ACTION_TO_LABEL_MAP[action]} size={ChipSize.SMALL} isPill />
  );
};

export default ActionChip;
