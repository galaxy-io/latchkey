import { create, type JsonObject } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";

import { type AuditEntry, AuditEntrySchema } from "@/gen/latchkey/v1/audit_pb";
import { type Binding, BindingSchema } from "@/gen/latchkey/v1/bindings_pb";
import {
  Action,
  type Domain,
  DomainSchema,
  type Kind,
  KindSchema,
  SubjectSchema,
  SubjectType,
} from "@/gen/latchkey/v1/common_pb";
import { type Group, GroupSchema, GroupSource } from "@/gen/latchkey/v1/groups_pb";
import { type Role, RoleSchema } from "@/gen/latchkey/v1/roles_pb";
import {
  type SubjectRecord,
  SubjectRecordSchema,
  SubjectSource,
} from "@/gen/latchkey/v1/subjects_pb";

import { createResourceScope, createTenantScope } from "@/components/binding/utils";

import {
  MOCK_ACTOR,
  MOCK_ADMIN_ROLE_NAME,
  MOCK_ALL_MEMBERS_GROUP_ID,
  MOCK_ALL_MEMBERS_GROUP_NAME,
  MOCK_BOOTSTRAP_ACTOR,
  MOCK_CREATOR_ROLE_NAME,
  MOCK_DIRECTORY_ACTOR,
  MOCK_TENANT_ID,
  MOCK_VIEWER_ROLE_NAME,
} from "@/mock/constants";
import { MOCK_ALCHEMY_LOGO_URL, MOCK_FILAMENT_LOGO_URL } from "@/mock/logos";
import {
  createBindingAuditPayload,
  createMembersAuditPayload,
  createRoleAuditPayload,
  createSubjectAuditPayload,
} from "@/mock/payloads";

import { createGroupMember, createSubjectMember } from "@/utils/members";
import { formatSubjectKey } from "@/utils/subjects";

const WRITE_ACTIONS = [Action.READ, Action.CREATE, Action.UPDATE, Action.DELETE];
const DAY_MS = 24 * 60 * 60 * 1000;
const NOW = Date.now();

const daysAgo = (days: number) => timestampFromDate(new Date(NOW - days * DAY_MS));

const user = (id: string) => create(SubjectSchema, { type: SubjectType.USER, id });
const service = (id: string) => create(SubjectSchema, { type: SubjectType.SERVICE, id });

const ALICE = user("u-alice");
const BOB = user("u-bob");
const CAROL = user("u-carol");
const ERIN = user("u-erin");
const CI_DEPLOYER = service("github-actions");

export const DOMAINS: Domain[] = [
  create(DomainSchema, {
    name: "alchemy",
    displayName: "Alchemy",
    logoUrl: MOCK_ALCHEMY_LOGO_URL,
  }),
  create(DomainSchema, {
    name: "filament",
    displayName: "Filament",
    logoUrl: MOCK_FILAMENT_LOGO_URL,
  }),
];

export const KINDS: Kind[] = [
  create(KindSchema, {
    name: "alchemy.function",
    displayName: "Function",
    actions: [...WRITE_ACTIONS, Action.INVOKE],
    resourceScoped: true,
  }),
  create(KindSchema, {
    name: "alchemy.invocation",
    displayName: "Invocation",
    actions: [Action.READ],
    parentKind: "alchemy.function",
  }),
  create(KindSchema, {
    name: "alchemy.host",
    displayName: "Host",
    actions: [Action.READ, Action.UPDATE],
    adminOnly: true,
  }),
  create(KindSchema, {
    name: "filament.pipeline",
    displayName: "Pipeline",
    actions: [...WRITE_ACTIONS, Action.INVOKE],
    resourceScoped: true,
  }),
  create(KindSchema, {
    name: "filament.run",
    displayName: "Run",
    actions: [Action.READ],
    parentKind: "filament.pipeline",
  }),
  create(KindSchema, {
    name: "filament.connection",
    displayName: "Connection",
    actions: [...WRITE_ACTIONS, Action.USE],
    resourceScoped: true,
  }),
  create(KindSchema, {
    name: "filament.worker",
    displayName: "Worker",
    actions: [Action.READ, Action.UPDATE],
    adminOnly: true,
  }),
  create(KindSchema, {
    name: "filament.job",
    displayName: "Job",
    actions: [Action.READ, Action.INVOKE],
    retired: true,
  }),
];

export const BUILTIN_ROLES: Role[] = [
  create(RoleSchema, {
    name: MOCK_ADMIN_ROLE_NAME,
    description: "Every action on every kind",
    builtin: true,
  }),
  create(RoleSchema, {
    name: MOCK_CREATOR_ROLE_NAME,
    description: "Every action on every kind that is not admin only",
    builtin: true,
  }),
  create(RoleSchema, {
    name: MOCK_VIEWER_ROLE_NAME,
    description: "Read on every kind that is not admin only",
    builtin: true,
  }),
];

const PIPELINE_EDITOR_ROLE = create(RoleSchema, {
  name: "pipeline-editor",
  description: "Edits and runs pipelines",
  permissions: [
    { kindPattern: "filament.pipeline", action: Action.INVOKE },
    { kindPattern: "filament.pipeline", action: Action.UPDATE },
  ],
});

const FUNCTION_DEPLOYER_ROLE = create(RoleSchema, {
  name: "function-deployer",
  description: "Ships and invokes functions",
  permissions: [
    { kindPattern: "alchemy.function", action: Action.INVOKE },
    { kindPattern: "alchemy.function", action: Action.UPDATE },
  ],
});

export const CUSTOM_ROLES: Role[] = [
  PIPELINE_EDITOR_ROLE,
  FUNCTION_DEPLOYER_ROLE,
  create(RoleSchema, {
    name: "connection-user",
    description: "Uses connections in pipelines",
    permissions: [
      { kindPattern: "filament.connection", action: Action.READ },
      { kindPattern: "filament.connection", action: Action.USE },
    ],
  }),
];

const BOB_RECORD = create(SubjectRecordSchema, {
  subject: BOB,
  source: SubjectSource.DIRECTORY,
  active: true,
  displayName: "Bob Ortiz",
  email: "bob@getgalaxy.io",
});

const CAROL_RECORD = create(SubjectRecordSchema, {
  subject: CAROL,
  source: SubjectSource.DIRECTORY,
  active: false,
  displayName: "Carol Diaz",
  email: "carol@getgalaxy.io",
});

export const SUBJECTS: SubjectRecord[] = [
  create(SubjectRecordSchema, {
    subject: ALICE,
    source: SubjectSource.DIRECTORY,
    active: true,
    displayName: "Alice Park",
    email: "alice@getgalaxy.io",
  }),
  BOB_RECORD,
  CAROL_RECORD,
  create(SubjectRecordSchema, {
    subject: user("u-derek"),
    source: SubjectSource.JIT,
    active: true,
    displayName: "Derek Shah",
    email: "derek@getgalaxy.io",
  }),
  create(SubjectRecordSchema, {
    subject: ERIN,
    source: SubjectSource.MANUAL,
    active: true,
    displayName: "Erin Walsh",
    email: "erin@getgalaxy.io",
  }),
  create(SubjectRecordSchema, {
    subject: CI_DEPLOYER,
    source: SubjectSource.MANUAL,
    active: true,
    displayName: "GitHub Actions",
  }),
];

const DATA_ENG_GROUP_ID = "g-data-eng";
const PLATFORM_GROUP_ID = "g-platform";

export const GROUPS: Group[] = [
  create(GroupSchema, {
    id: MOCK_ALL_MEMBERS_GROUP_ID,
    name: MOCK_ALL_MEMBERS_GROUP_NAME,
    source: GroupSource.BUILTIN,
  }),
  create(GroupSchema, {
    id: DATA_ENG_GROUP_ID,
    name: "data-eng",
    source: GroupSource.DIRECTORY,
    externalId: "00g1dataeng",
  }),
  create(GroupSchema, {
    id: PLATFORM_GROUP_ID,
    name: "platform",
    source: GroupSource.MANUAL,
  }),
];

export const MEMBERSHIPS: Record<string, string[]> = {
  [DATA_ENG_GROUP_ID]: [BOB, CAROL].map(formatSubjectKey),
  [PLATFORM_GROUP_ID]: [ALICE, CI_DEPLOYER].map(formatSubjectKey),
};

const ALICE_ADMIN_BINDING = create(BindingSchema, {
  id: "b-alice-admin",
  role: MOCK_ADMIN_ROLE_NAME,
  member: createSubjectMember(ALICE),
  scope: createTenantScope(),
  createdBy: MOCK_BOOTSTRAP_ACTOR,
  createdAt: daysAgo(90),
});

const DATA_ENG_EDITOR_BINDING = create(BindingSchema, {
  id: "b-data-eng-editor",
  role: PIPELINE_EDITOR_ROLE.name,
  member: createGroupMember(DATA_ENG_GROUP_ID),
  scope: createResourceScope("filament.pipeline", "orders_daily"),
  createdBy: MOCK_ACTOR,
  createdAt: daysAgo(12),
});

const ERIN_DEPLOYER_BINDING = create(BindingSchema, {
  id: "b-erin-deployer",
  role: FUNCTION_DEPLOYER_ROLE.name,
  member: createSubjectMember(ERIN),
  scope: createResourceScope("alchemy.function", "embeddings"),
  createdBy: MOCK_ACTOR,
  createdAt: daysAgo(3),
});

const DATA_ENG_CONNECTIONS_BINDING = create(BindingSchema, {
  id: "b-data-eng-connections",
  role: "connection-user",
  member: createGroupMember(DATA_ENG_GROUP_ID),
  scope: createTenantScope(),
  createdBy: MOCK_ACTOR,
  createdAt: daysAgo(12),
});

export const BINDINGS: Binding[] = [
  create(BindingSchema, {
    id: "b-all-viewer",
    role: MOCK_VIEWER_ROLE_NAME,
    member: createGroupMember(MOCK_ALL_MEMBERS_GROUP_ID),
    scope: createTenantScope(),
    createdBy: MOCK_BOOTSTRAP_ACTOR,
    createdAt: daysAgo(90),
  }),
  ALICE_ADMIN_BINDING,
  create(BindingSchema, {
    id: "b-platform-creator",
    role: MOCK_CREATOR_ROLE_NAME,
    member: createGroupMember(PLATFORM_GROUP_ID),
    scope: createTenantScope(),
    createdBy: MOCK_ACTOR,
    createdAt: daysAgo(30),
  }),
  DATA_ENG_EDITOR_BINDING,
  ERIN_DEPLOYER_BINDING,
  DATA_ENG_CONNECTIONS_BINDING,
];

const auditEntry = (
  id: number,
  daysOld: number,
  actor: string,
  operation: string,
  before?: JsonObject,
  after?: JsonObject,
) =>
  create(AuditEntrySchema, {
    id: String(id),
    tenant: MOCK_TENANT_ID,
    revision: BigInt(id),
    actor,
    operation,
    before,
    after,
    createdAt: daysAgo(daysOld),
  });

export const AUDIT_ENTRIES: AuditEntry[] = [
  auditEntry(
    10,
    0.1,
    MOCK_DIRECTORY_ACTOR,
    "subject.update",
    createSubjectAuditPayload(create(SubjectRecordSchema, { ...CAROL_RECORD, active: true })),
    createSubjectAuditPayload(CAROL_RECORD),
  ),
  auditEntry(
    9,
    0.6,
    MOCK_ACTOR,
    "group.members",
    undefined,
    createMembersAuditPayload(PLATFORM_GROUP_ID, "added", [CI_DEPLOYER]),
  ),
  auditEntry(
    8,
    3,
    MOCK_ACTOR,
    "binding.create",
    undefined,
    createBindingAuditPayload(ERIN_DEPLOYER_BINDING),
  ),
  auditEntry(
    7,
    12,
    MOCK_ACTOR,
    "binding.create",
    undefined,
    createBindingAuditPayload(DATA_ENG_CONNECTIONS_BINDING),
  ),
  auditEntry(
    6,
    12,
    MOCK_ACTOR,
    "binding.create",
    undefined,
    createBindingAuditPayload(DATA_ENG_EDITOR_BINDING),
  ),
  auditEntry(
    5,
    18,
    MOCK_ACTOR,
    "role.create",
    undefined,
    createRoleAuditPayload(FUNCTION_DEPLOYER_ROLE),
  ),
  auditEntry(
    4,
    20,
    MOCK_ACTOR,
    "role.create",
    undefined,
    createRoleAuditPayload(PIPELINE_EDITOR_ROLE),
  ),
  auditEntry(
    3,
    30,
    MOCK_DIRECTORY_ACTOR,
    "group.members",
    undefined,
    createMembersAuditPayload(DATA_ENG_GROUP_ID, "added", [BOB, CAROL]),
  ),
  auditEntry(
    2,
    60,
    MOCK_DIRECTORY_ACTOR,
    "subject.create",
    undefined,
    createSubjectAuditPayload(BOB_RECORD),
  ),
  auditEntry(
    1,
    90,
    MOCK_BOOTSTRAP_ACTOR,
    "binding.create",
    undefined,
    createBindingAuditPayload(ALICE_ADMIN_BINDING),
  ),
];
