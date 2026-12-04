import type { FC } from "react";

import Box from "@galaxy-io/dls/layout/Box";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import Square from "@galaxy-io/dls/shapes/Square";
import Text, { TextSize, TextVariant, TextWeight } from "@galaxy-io/dls/text/Text";
import Widget from "@galaxy-io/dls/widget/Widget";

import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import MemberAvatar from "@/components/member/MemberAvatar";
import { formatMemberName, getMemberStatus } from "@/components/member/utils";

import { MEMBER_CARD_AVATAR_SIZE } from "@/pages/members/constants";

interface MemberCardProps {
  record: SubjectRecord;
  isSelected: boolean;
  onClick: () => void;
}

const MemberCard: FC<MemberCardProps> = ({ record, isSelected, onClick }) => {
  const name = formatMemberName(record);
  const detail = [record.email, record.subject?.id].find((value) => value && value !== name);
  const status = getMemberStatus(record.active);

  return (
    <Widget isInteractive onClick={onClick} isSelected={isSelected} ariaLabel={name}>
      <Flex
        direction={FlexDirection.COLUMN}
        alignItems={AlignItems.CENTER}
        gap={12}
        padding={[12, 0]}
        fillWidth
        minWidth={0}
      >
        <Box position="relative">
          <MemberAvatar record={record} size={MEMBER_CARD_AVATAR_SIZE} />
          <Box position="absolute" inset={{ right: 0, bottom: 0 }}>
            {status.hue ? (
              <Square color={status.hue} ariaLabel={status.label} />
            ) : (
              <Square ariaLabel={status.label} />
            )}
          </Box>
        </Box>
        <Flex
          direction={FlexDirection.COLUMN}
          alignItems={AlignItems.CENTER}
          gap={2}
          fillWidth
          minWidth={0}
        >
          <Text
            weight={TextWeight.MEDIUM}
            variant={record.active ? TextVariant.PRIMARY : TextVariant.TERTIARY}
            align="center"
            lineClamp={1}
            shouldTooltipOnOverflow
          >
            {name}
          </Text>
          {detail && (
            <Text
              size={TextSize.BODY_SM}
              variant={TextVariant.SECONDARY}
              align="center"
              lineClamp={1}
              shouldTooltipOnOverflow
            >
              {detail}
            </Text>
          )}
        </Flex>
      </Flex>
    </Widget>
  );
};

export default MemberCard;
