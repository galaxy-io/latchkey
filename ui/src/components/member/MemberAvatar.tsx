import type { FC } from "react";

import Avatar, { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";

import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { formatMemberName } from "@/components/member/utils";

interface MemberAvatarProps {
  record: SubjectRecord;
  size?: AvatarSize | number;
}

const MemberAvatar: FC<MemberAvatarProps> = ({ record, size = AvatarSize.SMALL }) => (
  <Avatar size={size} name={formatMemberName(record)} />
);

export default MemberAvatar;
