import { create } from "@bufbuild/protobuf";

import type { Member } from "@/gen/latchkey/v1/common_pb";
import { type Group, GroupSchema } from "@/gen/latchkey/v1/groups_pb";
import { type SubjectRecord, SubjectRecordSchema } from "@/gen/latchkey/v1/subjects_pb";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListGroupsInput, useListGroupsQuery } from "@/api/queries/groups";
import { createListSubjectsInput, useListSubjectsQuery } from "@/api/queries/subjects";

import { indexGroupsById, indexSubjectsByKey } from "@/utils/members";
import { formatSubjectKey } from "@/utils/subjects";

const NO_GROUPS: Group[] = [];
const NO_SUBJECTS: SubjectRecord[] = [];

interface MemberEntity {
  isLoading: boolean;
  group?: Group;
  record?: SubjectRecord;
}

export const useMemberEntity = (member: Member | undefined): MemberEntity => {
  const tenant = useLatchkeyTenant();
  const isGroup = member?.member.case === "groupId";
  const groupsQuery = useListGroupsQuery({
    input: createListGroupsInput(tenant),
    options: { enabled: isGroup },
  });
  const subjectsQuery = useListSubjectsQuery({
    input: createListSubjectsInput(tenant),
    options: { enabled: !isGroup },
  });
  const isLoading = groupsQuery.isLoading || subjectsQuery.isLoading;

  if (member?.member.case === "groupId") {
    const groupId = member.member.value;
    const group =
      indexGroupsById(groupsQuery.data?.groups ?? NO_GROUPS).get(groupId) ??
      create(GroupSchema, { id: groupId, name: groupId });
    return { isLoading, group };
  }

  const subject = member?.member.value;
  const record =
    indexSubjectsByKey(subjectsQuery.data?.subjects ?? NO_SUBJECTS).get(
      formatSubjectKey(subject),
    ) ?? create(SubjectRecordSchema, { subject, active: true });
  return { isLoading, record };
};
