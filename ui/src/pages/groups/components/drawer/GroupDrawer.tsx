import type { FC } from "react";

import { create } from "@bufbuild/protobuf";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import Drawer, { DrawerSize } from "@galaxy-io/dls/drawer/Drawer";
import Alert, { AlertVariant } from "@galaxy-io/dls/feedback/Alert";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import ConfirmDialog from "@galaxy-io/dls/modal/ConfirmDialog";
import InfiniteTable, { InfiniteTableSize } from "@galaxy-io/dls/table/InfiniteTable";
import { EMPTY_VALUE } from "@galaxy-io/dls/utils/format";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { DeleteGroupRequestSchema, type Group } from "@/gen/latchkey/v1/groups_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import CopyableId from "@/components/CopyableId";
import DrawerHeader from "@/components/DrawerHeader";
import DrawerSection from "@/components/DrawerSection";
import { GROUP_SOURCE_TO_READ_ONLY_REASON_MAP } from "@/components/group/constants";
import GroupAvatar from "@/components/group/GroupAvatar";
import GroupSourceLabel from "@/components/group/GroupSourceLabel";
import KeyValueList from "@/components/KeyValueList";
import KeyValueListRow from "@/components/KeyValueListRow";
import OverlayError from "@/components/OverlayError";

import { GROUP_DRAWER_ACCESS_COLUMNS } from "@/pages/groups/components/drawer/constants";
import GroupDrawerActions from "@/pages/groups/components/drawer/GroupDrawerActions";
import GroupDrawerMembers from "@/pages/groups/components/drawer/GroupDrawerMembers";
import { isGroupEditable } from "@/pages/groups/utils";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListBindingsInput, useListBindingsQuery } from "@/api/queries/bindings";
import {
  createListGroupsInput,
  createListMembersInput,
  useDeleteGroupMutation,
  useListGroupsQuery,
  useListMembersQuery,
} from "@/api/queries/groups";
import { createListSubjectsInput, useListSubjectsQuery } from "@/api/queries/subjects";

import { useConfirm } from "@/hooks/useConfirm";

import { isNotFoundError } from "@/utils/errors";
import { createGroupMember } from "@/utils/members";
import { formatSubjectKey } from "@/utils/subjects";

interface GroupDrawerProps {
  groupId: Group["id"] | undefined;
  isOpen: boolean;
  onClose: () => void;
  onGrantAccess: () => void;
  onRename: () => void;
  onOpenMember: (record: SubjectRecord) => void;
  onOpenBinding: (binding: Binding) => void;
}

const GroupDrawer: FC<GroupDrawerProps> = ({
  groupId,
  isOpen,
  onClose,
  onGrantAccess,
  onRename,
  onOpenMember,
  onOpenBinding,
}) => {
  const tenant = useLatchkeyTenant();
  const options = { enabled: !!groupId, retry: false };
  const groupsQuery = useListGroupsQuery({ input: createListGroupsInput(tenant), options });
  const membersQuery = useListMembersQuery({
    input: createListMembersInput(tenant, groupId ?? ""),
    options,
  });
  const subjectsQuery = useListSubjectsQuery({ input: createListSubjectsInput(tenant), options });
  const bindingsQuery = useListBindingsQuery({
    input: createListBindingsInput(tenant, {
      member: groupId ? createGroupMember(groupId) : undefined,
    }),
    options,
  });
  const { mutate: deleteGroup } = useDeleteGroupMutation();
  const confirm = useConfirm<Group>({
    entityLabel: "Group",
    onConfirm: (target, callbacks) =>
      deleteGroup(create(DeleteGroupRequestSchema, { tenant, groupId: target.id }), callbacks),
    onConfirmed: onClose,
  });

  const group = groupsQuery.data?.groups.find((candidate) => candidate.id === groupId);
  const isEditable = !!group && isGroupEditable(group);
  const readOnlyReason = group ? GROUP_SOURCE_TO_READ_ONLY_REASON_MAP[group.source] : null;
  const error = groupsQuery.error ?? membersQuery.error ?? subjectsQuery.error;
  const bindings = bindingsQuery.data?.bindings ?? [];

  const renderContent = () => {
    if (error || (groupsQuery.data && !group)) {
      const isNotFound = (groupsQuery.data && !group) || isNotFoundError(error);
      return (
        <OverlayError
          header={isNotFound ? "Group not found" : "Failed to load group"}
          description={isNotFound ? "This group is not in the tenant." : "Try again in a moment."}
          error={error}
          onClose={onClose}
        />
      );
    }

    if (!group || !membersQuery.data || !subjectsQuery.data) {
      return <PendingLayout />;
    }

    return (
      <Flex direction={FlexDirection.COLUMN} alignItems={AlignItems.STRETCH} gap={12}>
        <KeyValueList>
          <KeyValueListRow
            label="ID"
            value={<CopyableId value={group.id} ariaLabel="Copy group ID" />}
          />
          <KeyValueListRow label="Source" value={<GroupSourceLabel source={group.source} />} />
          <KeyValueListRow label="Directory ID" value={group.externalId || EMPTY_VALUE} isMono />
        </KeyValueList>
        <GroupDrawerMembers
          group={group}
          memberKeys={membersQuery.data.subjects.map(formatSubjectKey)}
          subjects={subjectsQuery.data.subjects}
          isEditable={isEditable}
          onMemberClick={onOpenMember}
        />
        <DrawerSection
          header="Access"
          count={bindingsQuery.isLoading ? undefined : bindings.length}
          emptyHeader="No access"
          emptyMessage="Grant the group a role and every member holds it."
          isLoading={bindingsQuery.isLoading}
          isError={bindingsQuery.isError}
          isFlush
        >
          <InfiniteTable<Binding>
            ariaLabel="Access"
            size={InfiniteTableSize.SMALL}
            columns={GROUP_DRAWER_ACCESS_COLUMNS}
            data={bindings}
            getRowId={(row) => row.id}
            onRowClick={onOpenBinding}
            hasHeader={false}
          />
        </DrawerSection>
      </Flex>
    );
  };

  return (
    <>
      <Drawer
        size={DrawerSize.MEDIUM}
        isOpen={isOpen}
        hasDividers
        onOpenChange={(next) => {
          if (!next) onClose();
        }}
        header={
          group ? (
            <DrawerHeader
              avatar={<GroupAvatar group={group} size={AvatarSize.MEDIUM} />}
              title={group.name}
              subheader="Group"
            />
          ) : (
            "Group"
          )
        }
        banner={
          readOnlyReason && (
            <Alert isBanner variant={AlertVariant.PRIMARY} header={readOnlyReason} />
          )
        }
        actions={
          group && (
            <GroupDrawerActions
              isEditable={isEditable}
              onGrantAccess={onGrantAccess}
              onRename={onRename}
              onDelete={() => confirm.handleOpen(group)}
            />
          )
        }
      >
        {renderContent()}
      </Drawer>
      <ConfirmDialog
        isOpen={isOpen && confirm.isOpen}
        onOpenChange={(next) => {
          if (!next) confirm.handleClose();
        }}
        onConfirm={confirm.handleConfirm}
        header={`Delete ${confirm.target?.name ?? "group"}?`}
        description="Remove its bindings first. Its members keep every other binding. Deleting a group cannot be undone."
        confirmValue={confirm.target?.name}
        label="Delete group"
        isDestructive
      />
    </>
  );
};

export default GroupDrawer;
