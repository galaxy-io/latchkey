import type { FC } from "react";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";

import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import MemberAvatar from "@/components/member/MemberAvatar";
import { formatMemberName } from "@/components/member/utils";

interface SubjectLabelProps {
  record: SubjectRecord;
  size?: AvatarSize;
}

const SubjectLabel: FC<SubjectLabelProps> = ({ record, size = AvatarSize.X_SMALL }) => (
  <Flex alignItems={AlignItems.CENTER} gap={8} minWidth={0}>
    <MemberAvatar record={record} size={size} />
    <Text
      size={TextSize.BODY_SM}
      variant={record.active ? TextVariant.PRIMARY : TextVariant.TERTIARY}
      lineClamp={1}
      shouldTooltipOnOverflow
    >
      {formatMemberName(record)}
    </Text>
  </Flex>
);

export default SubjectLabel;
