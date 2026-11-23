import type { FC } from "react";

import InfiniteTable, { InfiniteTableSize } from "@galaxy-io/dls/table/InfiniteTable";

import type { EffectiveBinding } from "@/gen/latchkey/v1/authorization_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";

import DrawerSection from "@/components/DrawerSection";

import {
  MEMBER_DRAWER_ACCESS_COLUMNS,
  MEMBER_DRAWER_GROUPS_COLUMNS,
} from "@/pages/members/components/drawer/constants";

interface MemberDrawerAccessProps {
  bindings: EffectiveBinding[];
  groupIds: string[];
  groups: Group[];
  onGroupClick: (group: Group) => void;
}

const MemberDrawerAccess: FC<MemberDrawerAccessProps> = ({
  bindings,
  groupIds,
  groups,
  onGroupClick,
}) => {
  const memberGroups = groups.filter((group) => groupIds.includes(group.id));

  return (
    <>
      <DrawerSection
        header="Access"
        count={bindings.length}
        emptyHeader="No access"
        emptyMessage="No binding names this member or a group they belong to."
        isFlush
      >
        <InfiniteTable<EffectiveBinding>
          ariaLabel="Access"
          size={InfiniteTableSize.SMALL}
          columns={MEMBER_DRAWER_ACCESS_COLUMNS}
          data={bindings}
          getRowId={(row) => row.binding?.id ?? ""}
          hasHeader={false}
        />
      </DrawerSection>
      <DrawerSection header="Groups" count={memberGroups.length} emptyHeader="No groups" isFlush>
        <InfiniteTable<Group>
          ariaLabel="Groups"
          size={InfiniteTableSize.SMALL}
          columns={MEMBER_DRAWER_GROUPS_COLUMNS}
          data={memberGroups}
          getRowId={(row) => row.id}
          onRowClick={onGroupClick}
          hasHeader={false}
        />
      </DrawerSection>
    </>
  );
};

export default MemberDrawerAccess;
