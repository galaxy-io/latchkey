import type { FC } from "react";

import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";

import { GroupSource } from "@/gen/latchkey/v1/groups_pb";

import { GROUP_SOURCE_TO_LABEL_MAP } from "@/components/group/constants";
import LatchkeySource from "@/components/latchkey/LatchkeySource";

interface GroupSourceLabelProps {
  source: GroupSource;
}

const GroupSourceLabel: FC<GroupSourceLabelProps> = ({ source }) =>
  source === GroupSource.BUILTIN ? (
    <LatchkeySource />
  ) : (
    <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY} lineClamp={1}>
      {GROUP_SOURCE_TO_LABEL_MAP[source]}
    </Text>
  );

export default GroupSourceLabel;
