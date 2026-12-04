export enum Flow {
  CREATE_ROLE = "CREATE_ROLE",
  EDIT_ROLE = "EDIT_ROLE",
  GRANT_ACCESS = "GRANT_ACCESS",
  ADD_MEMBER = "ADD_MEMBER",
  EDIT_MEMBER = "EDIT_MEMBER",
  CREATE_GROUP = "CREATE_GROUP",
  RENAME_GROUP = "RENAME_GROUP",
}

declare module "@tanstack/react-router" {
  interface StaticDataRouteOption {
    latchkey?: boolean;
  }
}

export enum LatchkeyNavItem {
  ACCESS = "ACCESS",
  KINDS = "KINDS",
  ROLES = "ROLES",
  MEMBERS = "MEMBERS",
  GROUPS = "GROUPS",
  BINDINGS = "BINDINGS",
  AUDIT = "AUDIT",
}
