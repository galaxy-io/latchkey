import type { FC } from "react";

import Avatar, { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";

import { type Group, GroupSource } from "@/gen/latchkey/v1/groups_pb";

import GalaxyTile from "@/components/galaxy/GalaxyTile";

interface GroupAvatarProps {
  group: Pick<Group, "id" | "name" | "source">;
  size?: AvatarSize;
}

const GroupAvatar: FC<GroupAvatarProps> = ({ group, size = AvatarSize.SMALL }) => {
  if (group.source === GroupSource.BUILTIN) {
    return <GalaxyTile size={size} />;
  }

  return <Avatar size={size} seed={`group:${group.id}`} name={group.name} isSquare />;
};

export default GroupAvatar;
