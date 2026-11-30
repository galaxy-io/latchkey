import { ROLE_CREATE_TITLE } from "@/components/role/constants";

import { RoleModalMode } from "@/pages/roles/components/modal/types";

export const ROLE_MODAL_MODE_TO_HEADER_MAP: Record<RoleModalMode, string> = {
  [RoleModalMode.CREATE]: ROLE_CREATE_TITLE,
  [RoleModalMode.EDIT]: "Edit role",
};

export const ROLE_MODAL_MODE_TO_SUBMIT_LABEL_MAP: Record<RoleModalMode, string> = {
  [RoleModalMode.CREATE]: "Create role",
  [RoleModalMode.EDIT]: "Save role",
};

export const ROLE_MODAL_MODE_TO_SUCCESS_HEADER_MAP: Record<RoleModalMode, string> = {
  [RoleModalMode.CREATE]: "Role created",
  [RoleModalMode.EDIT]: "Role saved",
};

export const ROLE_MODAL_MODE_TO_ERROR_HEADER_MAP: Record<RoleModalMode, string> = {
  [RoleModalMode.CREATE]: "Create failed",
  [RoleModalMode.EDIT]: "Save failed",
};

export const ROLE_MODAL_STALE_DESCRIPTION =
  "This role changed since you opened it. Close it and open it again to edit the latest.";

export const ROLE_MODAL_UNREGISTERED_HEADER = "No longer registered";

export const ROLE_MODAL_UNREGISTERED_TOOLTIP =
  "The role holds this, but its kind is retired, admin only or no longer registered. Uncheck it to remove it.";
