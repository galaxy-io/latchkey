import type { FC } from "react";

import pluralize from "pluralize";

import Avatar, { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import AvatarGroup, { AvatarGroupSize } from "@galaxy-io/dls/avatar/AvatarGroup";
import Skeleton from "@galaxy-io/dls/feedback/Skeleton";
import Box from "@galaxy-io/dls/layout/Box";
import Flex, { AlignItems, FlexDirection, JustifyContent } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import Text, { TextSize, TextVariant, TextWeight } from "@galaxy-io/dls/text/Text";
import { EMPTY_VALUE } from "@galaxy-io/dls/utils/format";
import Widget from "@galaxy-io/dls/widget/Widget";

import type { Group } from "@/gen/latchkey/v1/groups_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { GROUP_MEMBER_PREVIEW_COUNT } from "@/components/group/constants";
import GroupAvatar from "@/components/group/GroupAvatar";

import { GROUP_CARD_COUNT_SKELETON_WIDTH } from "@/pages/groups/constants";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListMembersInput, useListMembersQuery } from "@/api/queries/groups";

import { formatSubjectKey } from "@/utils/subjects";

interface GroupCardProps {
  group: Group;
  records: Map<string, SubjectRecord>;
  isSelected: boolean;
  onClick: () => void;
}

const GroupCard: FC<GroupCardProps> = ({ group, records, isSelected, onClick }) => {
  const tenant = useLatchkeyTenant();
  const { data, isError } = useListMembersQuery({
    input: createListMembersInput(tenant, group.id, GROUP_MEMBER_PREVIEW_COUNT),
  });
  const total = data?.pagination?.total ?? 0;

  const renderMemberCount = () => {
    if (isError) return EMPTY_VALUE;
    return total === 0 ? "No members" : pluralize("member", total, true);
  };

  return (
    <Widget isInteractive onClick={onClick} isSelected={isSelected} ariaLabel={group.name}>
      <Flex
        alignItems={AlignItems.CENTER}
        justifyContent={JustifyContent.SPACE_BETWEEN}
        gap={16}
        fillWidth
        minWidth={0}
      >
        <Flex alignItems={AlignItems.CENTER} gap={12} minWidth={0}>
          <GroupAvatar group={group} size={AvatarSize.MEDIUM} />
          <Flex direction={FlexDirection.COLUMN} gap={2} minWidth={0}>
            <Text
              size={TextSize.BODY_LG}
              weight={TextWeight.MEDIUM}
              lineClamp={1}
              shouldTooltipOnOverflow
            >
              {group.name}
            </Text>
            {data || isError ? (
              <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY} lineClamp={1}>
                {renderMemberCount()}
              </Text>
            ) : (
              <Box width={GROUP_CARD_COUNT_SKELETON_WIDTH}>
                <Skeleton />
              </Box>
            )}
          </Flex>
        </Flex>
        {data && data.subjects.length > 0 && (
          <FlexItem shrink={0}>
            <AvatarGroup size={AvatarGroupSize.MEDIUM} ariaLabel={`${group.name} members`}>
              {data.subjects.map((subject) => {
                const key = formatSubjectKey(subject);
                return <Avatar key={key} name={records.get(key)?.displayName || subject.id} />;
              })}
            </AvatarGroup>
          </FlexItem>
        )}
      </Flex>
    </Widget>
  );
};

export default GroupCard;
