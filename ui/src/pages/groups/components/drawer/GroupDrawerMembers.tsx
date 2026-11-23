import type { FC } from "react";

import { create } from "@bufbuild/protobuf";

import SelectInput, { SelectInputSize } from "@galaxy-io/dls/inputs/SelectInput";
import { MenuItem, MenuItemVariant } from "@galaxy-io/dls/menu/Menu";
import InfiniteTable, { InfiniteTableSize } from "@galaxy-io/dls/table/InfiniteTable";
import { ToastVariant } from "@galaxy-io/dls/toast/Toast";
import { useToast } from "@galaxy-io/dls/toast/useToast";

import {
  AddMembersRequestSchema,
  type Group,
  RemoveMembersRequestSchema,
} from "@/gen/latchkey/v1/groups_pb";
import { type SubjectRecord, SubjectRecordSchema } from "@/gen/latchkey/v1/subjects_pb";

import DrawerSection from "@/components/DrawerSection";
import { formatMemberName } from "@/components/member/utils";

import { GROUP_DRAWER_MEMBERS_COLUMNS } from "@/pages/groups/components/drawer/constants";

import { useLatchkeyTenant } from "@/module/hooks";

import { useAddMembersMutation, useRemoveMembersMutation } from "@/api/queries/groups";

import { getErrorMessage } from "@/utils/errors";
import { indexSubjectsByKey } from "@/utils/members";
import { formatSubjectKey, parseSubjectKey } from "@/utils/subjects";

interface GroupDrawerMembersProps {
  group: Group;
  memberKeys: string[];
  subjects: SubjectRecord[];
  isEditable: boolean;
  onMemberClick: (record: SubjectRecord) => void;
}

const GroupDrawerMembers: FC<GroupDrawerMembersProps> = ({
  group,
  memberKeys,
  subjects,
  isEditable,
  onMemberClick,
}) => {
  const { toast } = useToast();
  const tenant = useLatchkeyTenant();
  const { mutate: addMembers, isPending: isAdding } = useAddMembersMutation();
  const { mutate: removeMembers } = useRemoveMembersMutation();

  const records = indexSubjectsByKey(subjects);
  const members = memberKeys.map(
    (key) =>
      records.get(key) ??
      create(SubjectRecordSchema, { subject: parseSubjectKey(key), active: true }),
  );
  const memberKeySet = new Set(memberKeys);
  const candidates = subjects.filter(
    (record) => !memberKeySet.has(formatSubjectKey(record.subject)),
  );

  const handleError = (header: string, fallback: string) => (error: unknown) =>
    toast({ header, description: getErrorMessage(error, fallback), variant: ToastVariant.ERROR });

  const handleAdd = (key: string | null) => {
    const subject = key ? parseSubjectKey(key) : undefined;
    if (!subject) return;
    addMembers(
      create(AddMembersRequestSchema, { tenant, groupId: group.id, subjects: [subject] }),
      {
        onSuccess: () => toast({ header: "Member added to group", variant: ToastVariant.SUCCESS }),
        onError: handleError("Add failed", "Failed to add member"),
      },
    );
  };

  const handleRemove = (record: SubjectRecord) =>
    removeMembers(
      create(RemoveMembersRequestSchema, {
        tenant,
        groupId: group.id,
        subjects: record.subject ? [record.subject] : [],
      }),
      {
        onSuccess: () =>
          toast({ header: "Member removed from group", variant: ToastVariant.SUCCESS }),
        onError: handleError("Remove failed", "Failed to remove member"),
      },
    );

  return (
    <DrawerSection
      header="Members"
      count={members.length}
      emptyHeader="No members"
      isFlush
      toolbar={
        isEditable && (
          <SelectInput
            ariaLabel="Add a member"
            placeholder="Add a member..."
            options={candidates.map((record) => ({
              id: formatSubjectKey(record.subject),
              label: formatMemberName(record),
              description: record.displayName ? record.subject?.id : undefined,
            }))}
            value={null}
            onChange={handleAdd}
            isLoading={isAdding}
            size={SelectInputSize.SMALL}
            isSearchable
            fillWidth
          />
        )
      }
    >
      <InfiniteTable<SubjectRecord>
        ariaLabel="Members"
        size={InfiniteTableSize.SMALL}
        columns={GROUP_DRAWER_MEMBERS_COLUMNS}
        data={members}
        getRowId={(row) => formatSubjectKey(row.subject)}
        onRowClick={onMemberClick}
        rowActions={
          isEditable
            ? (row) => (
                <MenuItem
                  label="Remove from group"
                  variant={MenuItemVariant.ERROR}
                  onSelect={() => handleRemove(row)}
                />
              )
            : undefined
        }
        hasHeader={false}
      />
    </DrawerSection>
  );
};

export default GroupDrawerMembers;
