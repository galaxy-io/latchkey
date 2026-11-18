import type { Permission } from "@/gen/latchkey/v1/roles_pb";

export interface RolePermissionGroup {
  kindPattern: Permission["kindPattern"];
  actions: Permission["action"][];
}
