import type { FC } from "react";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";

import type { Group } from "@/gen/latchkey/v1/groups_pb";

import GroupAvatar from "@/components/group/GroupAvatar";
import GroupMemberCount from "@/components/group/GroupMemberCount";
import GroupSourceLabel from "@/components/group/GroupSourceLabel";
import HoverDetails from "@/components/HoverDetails";
import Mention from "@/components/Mention";

interface GroupMentionProps {
  group: Group;
}

const GroupMention: FC<GroupMentionProps> = ({ group }) => (
  <Mention
    label={group.name}
    details={
      <HoverDetails
        type="Group"
        header={group.name}
        subheader={group.id}
        avatar={<GroupAvatar group={group} size={AvatarSize.SMALL} />}
        rows={[
          { label: "Source", value: <GroupSourceLabel source={group.source} /> },
          { label: "Members", value: <GroupMemberCount groupId={group.id} /> },
        ]}
      />
    }
  />
);

export default GroupMention;
