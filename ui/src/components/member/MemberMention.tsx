import type { FC } from "react";

import Skeleton from "@galaxy-io/dls/feedback/Skeleton";
import Box from "@galaxy-io/dls/layout/Box";

import type { Member } from "@/gen/latchkey/v1/common_pb";

import GroupMention from "@/components/group/GroupMention";
import { MEMBER_LABEL_SKELETON_WIDTH } from "@/components/member/constants";
import { useMemberEntity } from "@/components/member/hooks/useMemberEntity";
import SubjectMention from "@/components/member/SubjectMention";

interface MemberMentionProps {
  member: Member | undefined;
}

const MemberMention: FC<MemberMentionProps> = ({ member }) => {
  const { isLoading, group, record } = useMemberEntity(member);

  if (isLoading) {
    return (
      <Box width={MEMBER_LABEL_SKELETON_WIDTH}>
        <Skeleton />
      </Box>
    );
  }

  if (group) return <GroupMention group={group} />;
  return record ? <SubjectMention record={record} /> : null;
};

export default MemberMention;
