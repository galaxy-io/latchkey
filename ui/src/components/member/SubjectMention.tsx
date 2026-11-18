import type { FC } from "react";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";

import { SubjectType } from "@/gen/latchkey/v1/common_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import HoverDetails from "@/components/HoverDetails";
import Mention from "@/components/Mention";
import {
  SUBJECT_SOURCE_TO_LABEL_MAP,
  SUBJECT_TYPE_TO_LABEL_MAP,
} from "@/components/member/constants";
import MemberAvatar from "@/components/member/MemberAvatar";
import MemberStatus from "@/components/member/MemberStatus";
import { formatMemberName } from "@/components/member/utils";

interface SubjectMentionProps {
  record: SubjectRecord;
}

const SubjectMention: FC<SubjectMentionProps> = ({ record }) => {
  const name = formatMemberName(record);

  return (
    <Mention
      label={name}
      details={
        <HoverDetails
          type="Member"
          header={name}
          subheader={record.subject?.id === name ? undefined : record.subject?.id}
          avatar={<MemberAvatar record={record} size={AvatarSize.SMALL} />}
          rows={[
            {
              label: "Type",
              value: SUBJECT_TYPE_TO_LABEL_MAP[record.subject?.type ?? SubjectType.UNSPECIFIED],
            },
            { label: "Source", value: SUBJECT_SOURCE_TO_LABEL_MAP[record.source] },
            { label: "Status", value: <MemberStatus isActive={record.active} /> },
          ]}
        />
      }
    />
  );
};

export default SubjectMention;
