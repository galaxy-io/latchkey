import type { FC } from "react";

import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import InfiniteTable, { InfiniteTableSize } from "@galaxy-io/dls/table/InfiniteTable";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Kind, Subject } from "@/gen/latchkey/v1/common_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

import AuditActor from "@/components/audit/AuditActor";
import type { BindingKindAccess } from "@/components/binding/types";
import { readBindingKindAccess } from "@/components/binding/utils";
import CopyableId from "@/components/CopyableId";
import DrawerSection from "@/components/DrawerSection";
import KeyValueList from "@/components/KeyValueList";
import KeyValueListRow from "@/components/KeyValueListRow";
import RoleName from "@/components/role/RoleName";

import {
  BINDING_DRAWER_ACCESS_COLUMNS,
  BINDING_DRAWER_MEMBERS_COLUMNS,
  BINDING_DRAWER_SCOPES_COLUMNS,
} from "@/pages/bindings/components/drawer/constants";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListMembersInput, useListMembersQuery } from "@/api/queries/groups";

import { formatTimestamp } from "@/utils/format";
import { formatSubjectKey } from "@/utils/subjects";

interface BindingDrawerContentProps {
  binding: Binding;
  role: Role | undefined;
  kinds: Kind[] | undefined;
  isAccessError: boolean;
  memberRoleBindings: Binding[];
  onBindingClick: (binding: Binding) => void;
  onMemberClick: (subject: Subject) => void;
}

const BindingDrawerContent: FC<BindingDrawerContentProps> = ({
  binding,
  role,
  kinds,
  isAccessError,
  memberRoleBindings,
  onBindingClick,
  onMemberClick,
}) => {
  const tenant = useLatchkeyTenant();
  const groupId = binding.member?.member.case === "groupId" ? binding.member.member.value : "";
  const membersQuery = useListMembersQuery({
    input: createListMembersInput(tenant, groupId),
    options: { enabled: !!groupId },
  });
  const isAccessLoading = !role || !kinds;
  const access = isAccessLoading ? [] : readBindingKindAccess(binding, role, kinds);
  const members = membersQuery.data?.subjects ?? [];

  return (
    <Flex direction={FlexDirection.COLUMN} alignItems={AlignItems.STRETCH} gap={12}>
      <KeyValueList>
        <KeyValueListRow
          label="ID"
          value={<CopyableId value={binding.id} ariaLabel="Copy binding ID" />}
        />
        <KeyValueListRow label="Role" value={<RoleName name={binding.role} />} />
        <KeyValueListRow label="Granted by" value={<AuditActor actor={binding.createdBy} />} />
        <KeyValueListRow label="Granted" value={formatTimestamp(binding.createdAt)} />
      </KeyValueList>
      <DrawerSection
        header="Access"
        count={isAccessLoading ? undefined : access.length}
        emptyHeader="No access"
        emptyMessage="Its role holds no action on what this binding covers."
        isLoading={isAccessLoading}
        isError={isAccessError}
        isFlush
      >
        <InfiniteTable<BindingKindAccess>
          ariaLabel="Access"
          size={InfiniteTableSize.SMALL}
          columns={BINDING_DRAWER_ACCESS_COLUMNS}
          data={access}
          getRowId={(row) => row.kind.name}
          hasHeader={false}
        />
      </DrawerSection>
      <DrawerSection
        header="Where it applies"
        count={memberRoleBindings.length}
        emptyHeader="Nowhere"
        isFlush
      >
        <InfiniteTable<Binding>
          ariaLabel="Where it applies"
          size={InfiniteTableSize.SMALL}
          columns={BINDING_DRAWER_SCOPES_COLUMNS}
          data={memberRoleBindings}
          getRowId={(row) => row.id}
          onRowClick={onBindingClick}
          hasHeader={false}
        />
      </DrawerSection>
      {groupId && (
        <DrawerSection
          header="Members"
          count={membersQuery.isLoading ? undefined : members.length}
          emptyHeader="No members"
          emptyMessage="The group is empty so this binding reaches no one."
          isLoading={membersQuery.isLoading}
          isError={membersQuery.isError}
          isFlush
        >
          <InfiniteTable<Subject>
            ariaLabel="Members"
            size={InfiniteTableSize.SMALL}
            columns={BINDING_DRAWER_MEMBERS_COLUMNS}
            data={members}
            getRowId={formatSubjectKey}
            onRowClick={onMemberClick}
            hasHeader={false}
          />
        </DrawerSection>
      )}
    </Flex>
  );
};

export default BindingDrawerContent;
