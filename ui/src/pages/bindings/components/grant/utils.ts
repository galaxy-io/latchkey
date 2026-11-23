import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { SubjectType } from "@/gen/latchkey/v1/common_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { readBindingScopeKind } from "@/components/binding/utils";

import {
  GRANT_ACCESS_GROUP_OPTION_GROUP,
  GRANT_ACCESS_SERVICE_OPTION_GROUP,
  GRANT_ACCESS_USER_OPTION_GROUP,
} from "@/pages/bindings/components/grant/constants";
import {
  type GrantAccessModalState,
  GrantAccessScopeType,
} from "@/pages/bindings/components/grant/types";

import { createGroupMember, formatMemberKey } from "@/utils/members";
import { formatSubjectKey } from "@/utils/subjects";

export const createGrantAccessMemberOptions = (groups: Group[], subjects: SubjectRecord[]) => [
  ...groups.map((group) => ({
    id: formatMemberKey(createGroupMember(group.id)),
    label: group.name,
    group: GRANT_ACCESS_GROUP_OPTION_GROUP,
  })),
  ...subjects.map((record) => ({
    id: formatSubjectKey(record.subject),
    label: record.displayName || record.subject?.id || "",
    description: record.displayName ? record.subject?.id : undefined,
    group:
      record.subject?.type === SubjectType.SERVICE
        ? GRANT_ACCESS_SERVICE_OPTION_GROUP
        : GRANT_ACCESS_USER_OPTION_GROUP,
    isDisabled: !record.active,
    disabledReason: record.active ? undefined : "Inactive members are denied everything",
  })),
];

interface GrantAccessModalSeed {
  memberKey?: string;
  groupId?: Group["id"];
  roleName?: Role["name"];
  binding?: Binding;
}

const createGrantAccessMemberKey = ({ memberKey, groupId, binding }: GrantAccessModalSeed) => {
  if (binding) return formatMemberKey(binding.member);
  if (groupId) return formatMemberKey(createGroupMember(groupId));
  return memberKey ?? null;
};

export const createGrantAccessModalState = (seed: GrantAccessModalSeed): GrantAccessModalState => {
  const kind = readBindingScopeKind(seed.binding);
  return {
    memberKey: createGrantAccessMemberKey(seed),
    role: seed.binding?.role ?? seed.roleName ?? null,
    scopeType: kind ? GrantAccessScopeType.RESOURCE : GrantAccessScopeType.TENANT,
    kind: kind ?? null,
    resourceId: "",
  };
};
