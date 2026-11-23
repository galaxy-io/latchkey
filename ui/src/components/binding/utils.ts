import { create } from "@bufbuild/protobuf";
import { EmptySchema } from "@bufbuild/protobuf/wkt";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { type Kind, type Scope, ScopeSchema } from "@/gen/latchkey/v1/common_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

import { TENANT_ONLY_ACTIONS } from "@/components/action/constants";
import { BINDING_SCOPE_TENANT_LABEL } from "@/components/binding/constants";
import type { BindingKindAccess } from "@/components/binding/types";
import { isRestrictedKind, matchesKindPattern } from "@/components/domain/utils";

export const createTenantScope = (): Scope =>
  create(ScopeSchema, { scope: { case: "tenant", value: create(EmptySchema) } });

export const createResourceScope = (kind: string, id: string): Scope =>
  create(ScopeSchema, { scope: { case: "resource", value: { kind, id } } });

const formatResourceScope = (scope: Scope | undefined) =>
  scope?.scope.case === "resource"
    ? `${scope.scope.value.kind} ${scope.scope.value.id}`
    : undefined;

export const formatBindingScope = (scope: Scope | undefined) =>
  formatResourceScope(scope) ?? BINDING_SCOPE_TENANT_LABEL;

export const formatBindingScopePhrase = (scope: Scope | undefined) =>
  formatResourceScope(scope) ?? "the tenant";

export const readBindingScopeKind = (binding: Binding | undefined) =>
  binding?.scope?.scope.case === "resource" ? binding.scope.scope.value.kind : undefined;

export const bindingAppliesToKind = (binding: Binding, kind: Kind) => {
  const scopeKind = readBindingScopeKind(binding);
  return scopeKind === undefined || scopeKind === kind.name || scopeKind === kind.parentKind;
};

export const readRoleKindActions = (role: Role | undefined, kind: Kind) =>
  !role || (!role.builtin && isRestrictedKind(kind))
    ? []
    : kind.actions.filter((action) =>
        role.permissions.some(
          (permission) =>
            permission.action === action && matchesKindPattern(permission.kindPattern, kind.name),
        ),
      );

export const readBindingKindActions = (binding: Binding, role: Role | undefined, kind: Kind) =>
  readBindingScopeKind(binding) === undefined
    ? readRoleKindActions(role, kind)
    : readRoleKindActions(role, kind).filter((action) => !TENANT_ONLY_ACTIONS.has(action));

export const readBindingKindAccess = (
  binding: Binding,
  role: Role | undefined,
  kinds: Kind[],
): BindingKindAccess[] =>
  kinds
    .filter((kind) => !kind.retired && bindingAppliesToKind(binding, kind))
    .map((kind) => ({ kind, actions: readBindingKindActions(binding, role, kind) }))
    .filter(({ actions }) => actions.length > 0);
