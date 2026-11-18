import type { JsonObject } from "@bufbuild/protobuf";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { type Subject, SubjectType } from "@/gen/latchkey/v1/common_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import {
  MOCK_ACTION_TO_WIRE_MAP,
  MOCK_BUILTIN_ROLE_NAME_TO_ID_MAP,
  MOCK_GROUP_SOURCE_TO_WIRE_MAP,
  MOCK_SUBJECT_SOURCE_TO_WIRE_MAP,
  MOCK_SUBJECT_TYPE_TO_WIRE_MAP,
} from "@/mock/constants";

const readMockRoleId = (roleName: string) =>
  MOCK_BUILTIN_ROLE_NAME_TO_ID_MAP[roleName] ?? `r-${roleName}`;

const createSubjectRefPayload = (subject: Subject | undefined): JsonObject => ({
  type: MOCK_SUBJECT_TYPE_TO_WIRE_MAP[subject?.type ?? SubjectType.UNSPECIFIED],
  id: subject?.id ?? "",
});

export const createRoleAuditPayload = (role: Role): JsonObject => ({
  id: readMockRoleId(role.name),
  name: role.name,
  ...(role.description ? { description: role.description } : {}),
  permissions: role.permissions.map((permission) => ({
    kind_pattern: permission.kindPattern,
    action: MOCK_ACTION_TO_WIRE_MAP[permission.action],
  })),
});

export const createGroupAuditPayload = (group: Group): JsonObject => ({
  id: group.id,
  name: group.name,
  source: MOCK_GROUP_SOURCE_TO_WIRE_MAP[group.source],
  ...(group.externalId ? { external_id: group.externalId } : {}),
});

export const createSubjectAuditPayload = (record: SubjectRecord): JsonObject => ({
  ...createSubjectRefPayload(record.subject),
  active: record.active,
  source: MOCK_SUBJECT_SOURCE_TO_WIRE_MAP[record.source],
  ...(record.displayName ? { display_name: record.displayName } : {}),
  ...(record.email ? { email: record.email } : {}),
});

export const createMembersAuditPayload = (
  groupId: string,
  change: "added" | "removed",
  subjects: Subject[],
): JsonObject => ({
  group_id: groupId,
  ...(subjects.length > 0 ? { [change]: subjects.map(createSubjectRefPayload) } : {}),
});

export const createBindingAuditPayload = (binding: Binding): JsonObject => {
  const member = binding.member?.member;
  const scope = binding.scope?.scope;
  return {
    id: binding.id,
    role_id: readMockRoleId(binding.role),
    member_type:
      member?.case === "groupId"
        ? "group"
        : MOCK_SUBJECT_TYPE_TO_WIRE_MAP[member?.value?.type ?? SubjectType.UNSPECIFIED],
    member_id: member?.case === "groupId" ? member.value : (member?.value?.id ?? ""),
    ...(scope?.case === "resource" ? { kind: scope.value.kind, resource_id: scope.value.id } : {}),
  };
};
