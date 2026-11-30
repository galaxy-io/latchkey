import type { Action } from "@/gen/latchkey/v1/common_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

export enum RoleModalMode {
  CREATE = "CREATE",
  EDIT = "EDIT",
}

export interface RoleModalState {
  name: Role["name"];
  description: Role["description"];
  permissionKeys: string[];
  etag: Role["etag"];
}

export interface RolePermissionsInputRow {
  kindPattern: string;
  label: string;
  actions: Action[];
}

export interface RolePermissionsInputDomain {
  domain: string;
  rows: RolePermissionsInputRow[];
}
