import type { Role } from "@/gen/latchkey/v1/roles_pb";

export const createRoleOptions = (roles: Role[]) =>
  roles.map((role) => ({
    id: role.name,
    label: role.name,
    description: role.description || undefined,
  }));
