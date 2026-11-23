import { GroupSource } from "@/gen/latchkey/v1/groups_pb";

export const GROUP_SOURCE_TO_LABEL_MAP: Record<GroupSource, string> = {
  [GroupSource.UNSPECIFIED]: "Unknown",
  [GroupSource.MANUAL]: "Manual",
  [GroupSource.DIRECTORY]: "Directory",
  [GroupSource.SCIM]: "SCIM",
  [GroupSource.BUILTIN]: "Latchkey",
};

export const GROUP_SOURCE_TO_READ_ONLY_REASON_MAP: Record<GroupSource, string | null> = {
  [GroupSource.UNSPECIFIED]: "Latchkey does not know who manages this group",
  [GroupSource.MANUAL]: null,
  [GroupSource.DIRECTORY]: "Edit this group in your identity provider",
  [GroupSource.SCIM]: "Edit this group in your identity provider",
  [GroupSource.BUILTIN]: "This is a default group powered by Latchkey",
};

export const GROUP_CREATE_TITLE = "New group";
export const GROUP_MEMBER_PREVIEW_COUNT = 6;
