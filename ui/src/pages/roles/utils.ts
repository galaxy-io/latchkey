import { isSearchMatch } from "@galaxy-io/dls/utils/search";

import type { Permission, Role } from "@/gen/latchkey/v1/roles_pb";

import type { RolePermissionGroup } from "@/pages/roles/types";

export const filterRoles = (roles: Role[], query = "") =>
  roles.filter((role) => isSearchMatch(query, role.name, role.description));

export const groupRolePermissions = (permissions: Permission[]): RolePermissionGroup[] => {
  const groups = new Map<string, Permission["action"][]>();
  for (const permission of permissions) {
    groups.set(permission.kindPattern, [
      ...(groups.get(permission.kindPattern) ?? []),
      permission.action,
    ]);
  }
  return [...groups.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([kindPattern, actions]) => ({
      kindPattern,
      actions,
    }));
};
