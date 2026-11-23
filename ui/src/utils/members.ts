import { create } from "@bufbuild/protobuf";

import { type Member, MemberSchema, type Subject } from "@/gen/latchkey/v1/common_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { createIndexer } from "@/utils/lookups";
import { formatSubjectKey, parseSubjectKey } from "@/utils/subjects";

const GROUP_MEMBER_KEY_PREFIX = "group:";

export const formatMemberKey = (member: Member | undefined) =>
  member?.member.case === "groupId"
    ? `${GROUP_MEMBER_KEY_PREFIX}${member.member.value}`
    : formatSubjectKey(member?.member.value);

export const parseMemberKey = (key: string): Member | undefined => {
  if (key.startsWith(GROUP_MEMBER_KEY_PREFIX)) {
    const groupId = key.slice(GROUP_MEMBER_KEY_PREFIX.length);
    return groupId ? createGroupMember(groupId) : undefined;
  }
  const subject = parseSubjectKey(key);
  return subject ? createSubjectMember(subject) : undefined;
};

export const createSubjectMember = (subject: Subject) =>
  create(MemberSchema, { member: { case: "subject", value: subject } });

export const createGroupMember = (groupId: string) =>
  create(MemberSchema, { member: { case: "groupId", value: groupId } });

export const createMemberNameLookup = (groups: Group[], subjects: SubjectRecord[]) => {
  const names = new Map<string, string>([
    ...groups.map((group): [string, string] => [
      `${GROUP_MEMBER_KEY_PREFIX}${group.id}`,
      group.name,
    ]),
    ...subjects.map((record): [string, string] => [
      formatSubjectKey(record.subject),
      record.displayName,
    ]),
  ]);
  return (member: Member | undefined) => names.get(formatMemberKey(member)) ?? "";
};

export const indexGroupsById = createIndexer((group: Group) => group.id);

export const indexSubjectsByKey = createIndexer((record: SubjectRecord) =>
  formatSubjectKey(record.subject),
);
