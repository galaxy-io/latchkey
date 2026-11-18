import type { RoleColor } from "@galaxy-io/dls/theme/tokens/types";

import { SubjectType } from "@/gen/latchkey/v1/common_pb";
import { SubjectSource } from "@/gen/latchkey/v1/subjects_pb";

export const MEMBER_LABEL_SKELETON_WIDTH = 120;

export const SUBJECT_TYPE_TO_LABEL_MAP: Record<SubjectType, string> = {
  [SubjectType.UNSPECIFIED]: "Unknown",
  [SubjectType.USER]: "User",
  [SubjectType.SERVICE]: "Service",
};

export const SUBJECT_SOURCE_TO_LABEL_MAP: Record<SubjectSource, string> = {
  [SubjectSource.UNSPECIFIED]: "Unknown",
  [SubjectSource.JIT]: "First sign-in",
  [SubjectSource.MANUAL]: "Manual",
  [SubjectSource.DIRECTORY]: "Directory",
  [SubjectSource.SCIM]: "SCIM",
  [SubjectSource.IMPORT]: "Import",
};

export const SUBJECT_SOURCE_TO_READ_ONLY_REASON_MAP: Record<SubjectSource, string | null> = {
  [SubjectSource.UNSPECIFIED]: null,
  [SubjectSource.JIT]: null,
  [SubjectSource.MANUAL]: null,
  [SubjectSource.DIRECTORY]: "Edit this member in your identity provider",
  [SubjectSource.SCIM]: "Edit this member in your identity provider",
  [SubjectSource.IMPORT]: null,
};

export interface MemberStatusDisplay {
  label: string;
  hue: RoleColor | undefined;
}

export const MEMBER_ACTIVE_STATUS: MemberStatusDisplay = { label: "Active", hue: "success" };
export const MEMBER_INACTIVE_STATUS: MemberStatusDisplay = { label: "Inactive", hue: undefined };

export const MEMBER_ADD_TITLE = "Add member";
