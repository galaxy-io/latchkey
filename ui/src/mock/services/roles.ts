import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, type ConnectRouter } from "@connectrpc/connect";

import { RoleSchema } from "@/gen/latchkey/v1/roles_pb";
import { RoleService } from "@/gen/latchkey/v1/service_pb";

import { createRoleAuditPayload } from "@/mock/payloads";
import {
  authorizeTenantAdmin,
  checkPermissions,
  checkRoleName,
  findCustomRole,
  findRole,
  isRoleBound,
  listRoles,
  readPermissionActions,
  recordAudit,
  store,
} from "@/mock/store";
import { normalizeMockPermissions, paginate, wait } from "@/mock/utils";

export const registerRoleServiceMock = ({ service }: ConnectRouter) => {
  service(RoleService, {
    listRoles: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const { page, pagination } = paginate(listRoles(), request.pagination);
      return { roles: page, pagination, revision: store.revision };
    },
    getRole: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      return { role: findRole(request.role), revision: store.revision };
    },
    createRole: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      readPermissionActions(request.permissions);
      checkRoleName(request.name);
      const role = create(RoleSchema, {
        name: request.name,
        description: request.description,
        permissions: checkPermissions(request.permissions),
      });
      store.customRoles = [...store.customRoles, role];
      return {
        role,
        revision: recordAudit("role.create", undefined, createRoleAuditPayload(role)),
      };
    },
    updateRole: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      readPermissionActions(request.permissions);
      const stored = findCustomRole(request.role);
      const permissions = checkPermissions(request.permissions);
      const before = create(RoleSchema, {
        ...stored,
        permissions: normalizeMockPermissions(stored.permissions),
      });
      const isUnchanged =
        request.description === before.description &&
        permissions.length === before.permissions.length &&
        permissions.every(
          (permission, index) =>
            permission.kindPattern === before.permissions[index]?.kindPattern &&
            permission.action === before.permissions[index]?.action,
        );
      if (isUnchanged) return { role: before, revision: store.revision };
      const role = create(RoleSchema, {
        name: before.name,
        description: request.description,
        permissions,
      });
      store.customRoles = store.customRoles.map((r) => (r.name === role.name ? role : r));
      return {
        role,
        revision: recordAudit(
          "role.update",
          createRoleAuditPayload(before),
          createRoleAuditPayload(role),
        ),
      };
    },
    deleteRole: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const role = findCustomRole(request.role);
      if (isRoleBound(role.name)) {
        throw new ConnectError(`role "${role.name}" has bindings`, Code.FailedPrecondition);
      }
      store.customRoles = store.customRoles.filter((r) => r.name !== role.name);
      return { revision: recordAudit("role.delete", createRoleAuditPayload(role)) };
    },
  });
};
