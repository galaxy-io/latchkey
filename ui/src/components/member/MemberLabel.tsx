import type { FC } from "react";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import Skeleton from "@galaxy-io/dls/feedback/Skeleton";
import Box from "@galaxy-io/dls/layout/Box";

import type { Member } from "@/gen/latchkey/v1/common_pb";

import GroupLabel from "@/components/group/GroupLabel";
import { MEMBER_LABEL_SKELETON_WIDTH } from "@/components/member/constants";
import { useMemberEntity } from "@/components/member/hooks/useMemberEntity";
import SubjectLabel from "@/components/member/SubjectLabel";

interface MemberLabelProps {
  member: Member | undefined;
  size?: AvatarSize;
}

const MemberLabel: FC<MemberLabelProps> = ({ member, size = AvatarSize.X_SMALL }) => {
  const { isLoading, group, record } = useMemberEntity(member);

  if (isLoading) {
    return (
      <Box width={MEMBER_LABEL_SKELETON_WIDTH}>
        <Skeleton />
      </Box>
    );
  }

  if (group) return <GroupLabel group={group} size={size} />;
  return record ? <SubjectLabel record={record} size={size} /> : null;
};

export default MemberLabel;
