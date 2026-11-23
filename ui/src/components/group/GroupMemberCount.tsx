import type { FC } from "react";

import Text, { TextSize, TextWeight } from "@galaxy-io/dls/text/Text";
import { EMPTY_VALUE, formatNumber } from "@galaxy-io/dls/utils/format";

import type { Group } from "@/gen/latchkey/v1/groups_pb";

import { GROUP_MEMBER_PREVIEW_COUNT } from "@/components/group/constants";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListMembersInput, useListMembersQuery } from "@/api/queries/groups";

interface GroupMemberCountProps {
  groupId: Group["id"];
}

const GroupMemberCount: FC<GroupMemberCountProps> = ({ groupId }) => {
  const tenant = useLatchkeyTenant();
  const { data } = useListMembersQuery({
    input: createListMembersInput(tenant, groupId, GROUP_MEMBER_PREVIEW_COUNT),
  });

  return (
    <Text size={TextSize.BODY_SM} weight={TextWeight.MEDIUM} align="right">
      {data ? formatNumber(data.pagination?.total ?? 0) : EMPTY_VALUE}
    </Text>
  );
};

export default GroupMemberCount;
