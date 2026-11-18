import { create, type JsonObject } from "@bufbuild/protobuf";
import { timestampNow } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, type HandlerContext } from "@connectrpc/connect";

import { type AuditEntry, AuditEntrySchema } from "@/gen/latchkey/v1/audit_pb";
import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { Action, type Kind, type Subject, SubjectType } from "@/gen/latchkey/v1/common_pb";
import { type Group, GroupSource } from "@/gen/latchkey/v1/groups_pb";
import { type Permission, PermissionSchema, type Role } from "@/gen/latchkey/v1/roles_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import {
  MOCK_ACTION_TO_WIRE_MAP,
  MOCK_ACTOR,
  MOCK_ADMIN_ROLE_NAME,
  MOCK_ALL_MEMBERS_GROUP_ID,
  MOCK_ALL_MEMBERS_GROUP_NAME,
  MOCK_CREATOR_ROLE_NAME,
  MOCK_GROUP_SOURCE_TO_WIRE_MAP,
  MOCK_SYNCED_SUBJECT_SOURCES,
  MOCK_TENANT_ID,
  MOCK_VIEWER_ROLE_NAME,
} from "@/mock/constants";
import {
  AUDIT_ENTRIES,
  BINDINGS,
  BUILTIN_ROLES,
  CUSTOM_ROLES,
  GROUPS,
  KINDS,
  MEMBERSHIPS,
  SUBJECTS,
} from "@/mock/seed";
import {
  compareMockText,
  createMockInvalidError,
  isMockRestrictedKind,
  isMockTenantOnlyAction,
  isSameMockSubject,
  matchesMockKindPattern,
  normalizeMockPermissions,
  readMockKindDomain,
  readMockPatternDomain,
} from "@/mock/utils";

import { formatSubjectKey, parseSubjectKey } from "@/utils/subjects";

interface MockStore {
  revision: bigint;
  customRoles: Role[];
  subjects: SubjectRecord[];
  groups: Group[];
  memberships: Record<string, string[]>;
  bindings: Binding[];
  audit: AuditEntry[];
}

export const store: MockStore = {
  revision: BigInt(AUDIT_ENTRIES.length),
  customRoles: [...CUSTOM_ROLES],
  subjects: [...SUBJECTS],
  groups: [...GROUPS],
  memberships: structuredClone(MEMBERSHIPS),
  bindings: [...BINDINGS],
  audit: [...AUDIT_ENTRIES],
};

export const recordAudit = (operation: string, before?: JsonObject, after?: JsonObject) => {
  store.revision += 1n;
  store.audit = [
    create(AuditEntrySchema, {
      id: String(store.audit.length + 1),
      tenant: MOCK_TENANT_ID,
      revision: store.revision,
      actor: MOCK_ACTOR,
      operation,
      before,
      after,
      createdAt: timestampNow(),
    }),
    ...store.audit,
  ];
  return store.revision;
};

export const findSubjectRecord = (subject: Subject | undefined) =>
  store.subjects.find((record) => isSameMockSubject(record.subject, subject));

export const findSubject = (subject: Subject): SubjectRecord => {
  const record = findSubjectRecord(subject);
  if (!record) throw new ConnectError(`subject ${formatSubjectKey(subject)}`, Code.NotFound);
  return record;
};

export const isSyncedSubject = (record: SubjectRecord) =>
  MOCK_SYNCED_SUBJECT_SOURCES.includes(record.source);

const isActiveSubject = (subject: Subject) =>
  findSubjectRecord(subject)?.active ?? subject.type === SubjectType.USER;

export const listGroupMemberKeys = (groupId: string): string[] =>
  groupId === MOCK_ALL_MEMBERS_GROUP_ID
    ? store.subjects
        .filter((record) => record.active && record.subject?.type === SubjectType.USER)
        .map((record) => formatSubjectKey(record.subject))
    : (store.memberships[groupId] ?? []);

export const listSubjectGroupIds = (subject: Subject): string[] => {
  const key = formatSubjectKey(subject);
  const groupIds = Object.entries(store.memberships)
    .filter(([, keys]) => keys.includes(key))
    .map(([groupId]) => groupId);
  if (subject.type === SubjectType.USER) groupIds.push(MOCK_ALL_MEMBERS_GROUP_ID);
  return [...new Set(groupIds)].sort(compareMockText);
};

export const isBindingMember = (binding: Binding, subject: Subject, groupIds: string[]) => {
  const member = binding.member?.member;
  if (member?.case === "groupId") return groupIds.includes(member.value);
  return member?.case === "subject" && isSameMockSubject(member.value, subject);
};

const BUILTIN_ROLE_HOLDS: Record<string, (kind: Kind, action: Action) => boolean> = {
  [MOCK_ADMIN_ROLE_NAME]: () => true,
  [MOCK_CREATOR_ROLE_NAME]: (kind) => !isMockRestrictedKind(kind),
  [MOCK_VIEWER_ROLE_NAME]: (kind, action) => action === Action.READ && !isMockRestrictedKind(kind),
};

export const roleHolds = (role: Role, kind: Kind, action: Action) => {
  if (role.builtin) return BUILTIN_ROLE_HOLDS[role.name]?.(kind, action) ?? false;
  if (isMockRestrictedKind(kind)) return false;
  return role.permissions.some(
    (permission) =>
      permission.action === action && matchesMockKindPattern(permission.kindPattern, kind.name),
  );
};

export const roleGrantsOnResource = (role: Role, kind: Kind) =>
  kind.actions.some((action) => !isMockTenantOnlyAction(action) && roleHolds(role, kind, action));

const listRoleGrants = (role: Role): Permission[] =>
  [...KINDS]
    .filter((kind) => !kind.retired)
    .sort((a, b) => compareMockText(a.name, b.name))
    .flatMap((kind) =>
      kind.actions
        .filter((action) => roleHolds(role, kind, action))
        .map((action) => create(PermissionSchema, { kindPattern: kind.name, action })),
    );

export const listRoles = (): Role[] => [
  ...BUILTIN_ROLES.map((role) => ({ ...role, permissions: listRoleGrants(role) })),
  ...[...store.customRoles].sort((a, b) => compareMockText(a.name, b.name)),
];

export const findRole = (name: string): Role => {
  const role = listRoles().find((candidate) => candidate.name === name);
  if (!role) throw new ConnectError(`role "${name}"`, Code.NotFound);
  return role;
};

export const findCustomRole = (name: string): Role => {
  const role = findRole(name);
  if (role.builtin) throw new ConnectError(`role "${name}" is built in`, Code.FailedPrecondition);
  return role;
};

const checkName = (what: string, name: string) => {
  if (!name || name.trim() !== name) throw createMockInvalidError(`${what} name "${name}"`);
};

export const checkRoleName = (name: string) => {
  checkName("role", name);
  if (BUILTIN_ROLES.some((role) => role.name.toLowerCase() === name.toLowerCase())) {
    throw new ConnectError(`role "${name}" is built in`, Code.AlreadyExists);
  }
  if (store.customRoles.some((role) => role.name === name)) {
    throw new ConnectError(`role "${name}"`, Code.AlreadyExists);
  }
};

export const readPermissionActions = (permissions: Permission[]) => {
  for (const permission of permissions) {
    if (!MOCK_ACTION_TO_WIRE_MAP[permission.action]) {
      throw createMockInvalidError(`permission on "${permission.kindPattern}": unknown action`);
    }
  }
};

export const checkPermissions = (permissions: Permission[]): Permission[] => {
  for (const permission of permissions) {
    const domain = readMockPatternDomain(permission.kindPattern);
    if (domain !== undefined) {
      if (!KINDS.some((kind) => readMockKindDomain(kind.name) === domain)) {
        throw createMockInvalidError(`domain "${domain}"`);
      }
      continue;
    }
    const kind = KINDS.find((candidate) => candidate.name === permission.kindPattern);
    if (!kind || kind.retired || kind.adminOnly || !kind.actions.includes(permission.action)) {
      throw createMockInvalidError(
        `${MOCK_ACTION_TO_WIRE_MAP[permission.action]} on "${permission.kindPattern}"`,
      );
    }
  }
  return normalizeMockPermissions(permissions);
};

export const findGroup = (groupId: string): Group => {
  const group = store.groups.find((candidate) => candidate.id === groupId);
  if (!group) throw new ConnectError(`group ${groupId}`, Code.NotFound);
  return group;
};

export const findManualGroup = (groupId: string): Group => {
  const group = findGroup(groupId);
  if (group.source !== GroupSource.MANUAL) {
    throw new ConnectError(
      `group "${group.name}" is ${MOCK_GROUP_SOURCE_TO_WIRE_MAP[group.source]}`,
      Code.FailedPrecondition,
    );
  }
  return group;
};

export const checkGroupName = (name: string) => {
  checkName("group", name);
  if (name.toLowerCase() === MOCK_ALL_MEMBERS_GROUP_NAME.toLowerCase()) {
    throw new ConnectError(`"${MOCK_ALL_MEMBERS_GROUP_NAME}" is built in`, Code.AlreadyExists);
  }
  if (store.groups.some((group) => group.source === GroupSource.MANUAL && group.name === name)) {
    throw new ConnectError(`group "${name}"`, Code.AlreadyExists);
  }
};

export const isRoleBound = (roleName: string) =>
  store.bindings.some((binding) => binding.role === roleName);

export const isGroupBound = (groupId: string) =>
  store.bindings.some(
    (binding) =>
      binding.member?.member.case === "groupId" && binding.member.member.value === groupId,
  );

const MOCK_CALLER = parseSubjectKey(MOCK_ACTOR);

const isMockCallerAdmin = () => {
  if (!MOCK_CALLER || !isActiveSubject(MOCK_CALLER)) return false;
  const groupIds = listSubjectGroupIds(MOCK_CALLER);
  return store.bindings.some(
    (binding) =>
      binding.role === MOCK_ADMIN_ROLE_NAME &&
      binding.scope?.scope.case === "tenant" &&
      isBindingMember(binding, MOCK_CALLER, groupIds),
  );
};

export const denyMockCall = (context: HandlerContext) =>
  new ConnectError(
    `${MOCK_ACTOR} may not call /${context.service.typeName}/${context.method.name}`,
    Code.PermissionDenied,
  );

export const authorizeTenantAdmin = (context: HandlerContext, tenant: string) => {
  if (tenant !== MOCK_TENANT_ID || !isMockCallerAdmin()) throw denyMockCall(context);
};

export const authorizeTenantAdminOrSelf = (
  context: HandlerContext,
  tenant: string,
  subject: Subject | undefined,
) => {
  if (tenant !== MOCK_TENANT_ID) throw denyMockCall(context);
  if (isMockCallerAdmin()) return;
  const isSelf =
    !!MOCK_CALLER &&
    subject?.type !== SubjectType.UNSPECIFIED &&
    isSameMockSubject(subject, MOCK_CALLER) &&
    isActiveSubject(MOCK_CALLER);
  if (!isSelf) throw denyMockCall(context);
};
