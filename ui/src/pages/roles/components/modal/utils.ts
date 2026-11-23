import { create } from "@bufbuild/protobuf";

import { Action, type Kind } from "@/gen/latchkey/v1/common_pb";
import { type Permission, PermissionSchema, type Role } from "@/gen/latchkey/v1/roles_pb";

import { DOMAIN_WILDCARD_SUFFIX } from "@/components/domain/constants";
import { groupKindsByDomain, readKindDomain } from "@/components/domain/utils";
import { formatKindLabel } from "@/components/kind/utils";

import { ROLE_MODAL_RESTRICTED_DOMAIN } from "@/pages/roles/components/modal/constants";
import type {
  RoleModalState,
  RolePermissionsInputDomain,
} from "@/pages/roles/components/modal/types";

import { mapOptionIdToEnum } from "@/utils/select";

const PERMISSION_KEY_SEPARATOR = " ";

export const createPermissionKey = (kindPattern: string, action: Action) =>
  `${kindPattern}${PERMISSION_KEY_SEPARATOR}${action}`;

export const mapPermissionKeysToPermissions = (keys: string[]): Permission[] =>
  keys.map((key) => {
    const [kindPattern = "", action = "0"] = key.split(PERMISSION_KEY_SEPARATOR);
    return create(PermissionSchema, { kindPattern, action: mapOptionIdToEnum(Action, action) });
  });

export const createRoleModalState = (role: Role): RoleModalState => ({
  name: role.name,
  description: role.description,
  permissionKeys: role.permissions.map((p) => createPermissionKey(p.kindPattern, p.action)).sort(),
});

export const hasRoleModalChanges = (state: RoleModalState, initial: RoleModalState) =>
  state.description.trim() !== initial.description.trim() ||
  [...state.permissionKeys].sort().join() !== [...initial.permissionKeys].sort().join();

const isGrantableKind = (kind: Kind) =>
  !kind.adminOnly && !kind.retired && readKindDomain(kind.name) !== ROLE_MODAL_RESTRICTED_DOMAIN;

export const getRolePermissionsInputDomains = (kinds: Kind[]): RolePermissionsInputDomain[] =>
  groupKindsByDomain(kinds.filter(isGrantableKind)).map(([domain, sorted]) => {
    const wildcardActions = [...new Set(sorted.flatMap((kind) => kind.actions))];
    return {
      domain,
      rows: [
        {
          kindPattern: `${domain}${DOMAIN_WILDCARD_SUFFIX}`,
          label: `${domain}${DOMAIN_WILDCARD_SUFFIX}`,
          actions: wildcardActions.sort((a, b) => a - b),
        },
        ...sorted.map((kind) => ({
          kindPattern: kind.name,
          label: formatKindLabel(kind),
          actions: [...kind.actions].sort((a, b) => a - b),
        })),
      ],
    };
  });
