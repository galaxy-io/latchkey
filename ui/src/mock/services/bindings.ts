import { create } from "@bufbuild/protobuf";
import { timestampNow } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, type ConnectRouter } from "@connectrpc/connect";

import { type Binding, BindingSchema } from "@/gen/latchkey/v1/bindings_pb";
import type { Member, Scope } from "@/gen/latchkey/v1/common_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";
import { BindingService } from "@/gen/latchkey/v1/service_pb";

import { MOCK_ACTOR } from "@/mock/constants";
import { createBindingAuditPayload } from "@/mock/payloads";
import { KINDS } from "@/mock/seed";
import {
  authorizeTenantAdmin,
  denyMockCall,
  findRole,
  findSubjectRecord,
  recordAudit,
  roleGrantsOnResource,
  store,
} from "@/mock/store";
import { createMockInvalidError, paginate, readMockSubject, wait } from "@/mock/utils";

import { formatMemberKey } from "@/utils/members";

const readMember = (member: Member | undefined): Member => {
  if (member?.member.case === "subject") readMockSubject(member.member.value);
  else if (member?.member.case !== "groupId") {
    throw createMockInvalidError("member needs a subject or a group id");
  }
  return member;
};

const readScope = (scope: Scope | undefined) => {
  const value = scope?.scope;
  if (value?.case === "tenant") return { kind: "", resourceId: "" };
  if (value?.case !== "resource") throw createMockInvalidError("scope needs tenant or a resource");
  if (!value.value.kind || !value.value.id) {
    throw createMockInvalidError("a resource scope needs a kind and an id");
  }
  return { kind: value.value.kind, resourceId: value.value.id };
};

const readBindingScope = (binding: Binding) => {
  const value = binding.scope?.scope;
  return value?.case === "resource"
    ? { kind: value.value.kind, resourceId: value.value.id }
    : { kind: "", resourceId: "" };
};

const checkMember = (member: Member) => {
  const exists =
    member.member.case === "subject"
      ? !!findSubjectRecord(member.member.value)
      : store.groups.some((group) => group.id === member.member.value);
  if (!exists) throw createMockInvalidError(`member ${formatMemberKey(member)}`);
};

const checkScope = (role: Role, kindName: string) => {
  if (!kindName) return;
  const kind = KINDS.find((candidate) => candidate.name === kindName);
  if (!kind || kind.retired || !kind.resourceScoped) {
    throw createMockInvalidError(`kind "${kindName}" cannot scope a binding`);
  }
  if (!roleGrantsOnResource(role, kind)) {
    throw createMockInvalidError(`role "${role.name}" grants nothing on one ${kindName}`);
  }
};

const readBindingFilter = (member: Member | undefined, scope: Scope | undefined) => {
  const memberKey = member ? formatMemberKey(readMember(member)) : undefined;
  const value = scope?.scope;
  if (scope && value?.case !== "tenant" && value?.case !== "resource") {
    throw createMockInvalidError("scope filter needs tenant or a resource");
  }
  if (value?.case === "resource" && !value.value.kind) {
    throw createMockInvalidError("a resource scope filter needs a kind");
  }
  return (binding: Binding) => {
    const actual = readBindingScope(binding);
    return (
      (!memberKey || formatMemberKey(binding.member) === memberKey) &&
      (value?.case !== "tenant" || !actual.kind) &&
      (value?.case !== "resource" ||
        (actual.kind === value.value.kind &&
          (!value.value.id || actual.resourceId === value.value.id)))
    );
  };
};

export const registerBindingServiceMock = ({ service }: ConnectRouter) => {
  service(BindingService, {
    listBindings: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const matches = readBindingFilter(request.member, request.scope);
      const bindings = store.bindings.filter(
        (binding) => matches(binding) && (!request.role || binding.role === request.role),
      );
      const { page, pagination } = paginate(bindings, request.pagination);
      return { bindings: page, pagination, revision: store.revision };
    },
    createBinding: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const member = readMember(request.member);
      const { kind, resourceId } = readScope(request.scope);
      const role = findRole(request.role);
      checkMember(member);
      const memberKey = formatMemberKey(member);
      const existing = store.bindings.find((binding) => {
        const actual = readBindingScope(binding);
        return (
          binding.role === role.name &&
          formatMemberKey(binding.member) === memberKey &&
          actual.kind === kind &&
          actual.resourceId === resourceId
        );
      });
      if (existing) return { binding: existing, revision: store.revision };
      checkScope(role, kind);
      const binding = create(BindingSchema, {
        id: crypto.randomUUID(),
        role: role.name,
        member,
        scope: request.scope,
        createdBy: MOCK_ACTOR,
        createdAt: timestampNow(),
      });
      store.bindings = [...store.bindings, binding];
      return {
        binding,
        revision: recordAudit("binding.create", undefined, createBindingAuditPayload(binding)),
      };
    },
    deleteBinding: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const removed = store.bindings.find((binding) => binding.id === request.bindingId);
      if (!removed) throw new ConnectError(`binding ${request.bindingId}`, Code.NotFound);
      store.bindings = store.bindings.filter((binding) => binding.id !== removed.id);
      return { revision: recordAudit("binding.delete", createBindingAuditPayload(removed)) };
    },
    purgeResource: async (_request, context) => {
      await wait();
      throw denyMockCall(context);
    },
  });
};
