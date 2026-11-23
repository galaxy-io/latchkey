import { Action, SubjectType } from "@/gen/latchkey/v1/common_pb";
import { GroupSource } from "@/gen/latchkey/v1/groups_pb";
import { SubjectSource } from "@/gen/latchkey/v1/subjects_pb";

export const MOCK_LATENCY_MS = 300;
export const MOCK_DEFAULT_PAGE_SIZE = 25;
export const MOCK_MAX_PAGE_SIZE = 1000;
export const MOCK_MAX_CURSOR_OFFSET = 2 ** 31 - 1;
export const MOCK_INSTANCE_REVISION = 1n;

export const MOCK_TENANT_ID = "galaxy";
export const MOCK_ACTOR = "user:u-alice";
export const MOCK_BOOTSTRAP_ACTOR = "bootstrap";
export const MOCK_DIRECTORY_ACTOR = "directory";

export const MOCK_ALL_MEMBERS_GROUP_ID = "g-all-members";
export const MOCK_ALL_MEMBERS_GROUP_NAME = "Everyone";
export const MOCK_RESTRICTED_DOMAIN = "latchkey";
export const MOCK_KIND_WILDCARD_SUFFIX = ".*";
export const MOCK_TENANT_ONLY_ACTIONS: Action[] = [Action.READ, Action.CREATE];

export const MOCK_ADMIN_ROLE_NAME = "admin";
export const MOCK_CREATOR_ROLE_NAME = "creator";
export const MOCK_VIEWER_ROLE_NAME = "viewer";

export const MOCK_BUILTIN_ROLE_NAME_TO_ID_MAP: Record<string, string> = {
  [MOCK_ADMIN_ROLE_NAME]: "00000000-0000-0000-0000-000000000001",
  [MOCK_CREATOR_ROLE_NAME]: "00000000-0000-0000-0000-000000000002",
  [MOCK_VIEWER_ROLE_NAME]: "00000000-0000-0000-0000-000000000003",
};

export const MOCK_ACTION_TO_WIRE_MAP: Record<Action, string> = {
  [Action.UNSPECIFIED]: "",
  [Action.READ]: "read",
  [Action.CREATE]: "create",
  [Action.UPDATE]: "update",
  [Action.DELETE]: "delete",
  [Action.INVOKE]: "invoke",
  [Action.USE]: "use",
};

export const MOCK_SUBJECT_TYPE_TO_WIRE_MAP: Record<SubjectType, string> = {
  [SubjectType.UNSPECIFIED]: "",
  [SubjectType.USER]: "user",
  [SubjectType.SERVICE]: "service",
};

export const MOCK_SUBJECT_SOURCE_TO_WIRE_MAP: Record<SubjectSource, string> = {
  [SubjectSource.UNSPECIFIED]: "",
  [SubjectSource.JIT]: "jit",
  [SubjectSource.MANUAL]: "manual",
  [SubjectSource.DIRECTORY]: "directory",
  [SubjectSource.SCIM]: "scim",
  [SubjectSource.IMPORT]: "import",
};

export const MOCK_GROUP_SOURCE_TO_WIRE_MAP: Record<GroupSource, string> = {
  [GroupSource.UNSPECIFIED]: "",
  [GroupSource.MANUAL]: "manual",
  [GroupSource.DIRECTORY]: "directory",
  [GroupSource.SCIM]: "scim",
  [GroupSource.BUILTIN]: "builtin",
};

export const MOCK_SYNCED_SUBJECT_SOURCES: SubjectSource[] = [
  SubjectSource.DIRECTORY,
  SubjectSource.SCIM,
];
