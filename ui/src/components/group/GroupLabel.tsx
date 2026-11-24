import type { FC } from "react";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import Text, { TextSize } from "@galaxy-io/dls/text/Text";

import type { Group } from "@/gen/latchkey/v1/groups_pb";

import GroupAvatar from "@/components/group/GroupAvatar";

interface GroupLabelProps {
  group: Pick<Group, "id" | "name" | "source">;
  size?: AvatarSize;
}

const GroupLabel: FC<GroupLabelProps> = ({ group, size = AvatarSize.X_SMALL }) => (
  <Flex alignItems={AlignItems.CENTER} gap={8} minWidth={0}>
    <GroupAvatar group={group} size={size} />
    <Text size={TextSize.BODY_SM} lineClamp={1} shouldTooltipOnOverflow>
      {group.name}
    </Text>
  </Flex>
);

export default GroupLabel;
