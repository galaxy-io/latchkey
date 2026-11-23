import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Action, Kind, Member } from "@/gen/latchkey/v1/common_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

export enum AccessView {
  DOMAIN = "DOMAIN",
  MEMBER = "MEMBER",
}

export enum AccessNodeType {
  MEMBER = "MEMBER",
  DOMAIN = "DOMAIN",
  KIND = "KIND",
  ROLE = "ROLE",
  BINDING = "BINDING",
}

export interface AccessNode {
  id: string;
  type: AccessNodeType;
  depth: number;
  domain: string;
  member?: Member;
  kind?: Kind;
  role?: Role;
  actions: Action[];
  binding?: Binding;
  appliesCount: number;
  appliesNoun: string;
  children: AccessNode[];
}

export interface AccessRow extends Omit<AccessNode, "children"> {
  childCount: number;
  isExpanded: boolean;
}

export enum AccessShapeFilter {
  TENANT = "TENANT",
  RESOURCE = "RESOURCE",
  GROUPS = "GROUPS",
  USERS = "USERS",
  SERVICES = "SERVICES",
  DEFAULT_ROLES = "DEFAULT_ROLES",
  CUSTOM_ROLES = "CUSTOM_ROLES",
}

export interface AccessShapeRow {
  filter: AccessShapeFilter;
  label: string;
  count: number;
}

export interface AccessShapeSection {
  label: string;
  rows: AccessShapeRow[];
}
