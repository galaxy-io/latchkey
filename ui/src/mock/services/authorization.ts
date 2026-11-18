import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, type ConnectRouter } from "@connectrpc/connect";

import {
  CheckResponseSchema,
  DenyReason,
  EffectiveBindingSchema,
} from "@/gen/latchkey/v1/authorization_pb";
import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { Action, type Kind, type Subject, SubjectType } from "@/gen/latchkey/v1/common_pb";
import { AuthorizationService } from "@/gen/latchkey/v1/service_pb";

import { MOCK_ACTION_TO_WIRE_MAP, MOCK_INSTANCE_REVISION } from "@/mock/constants";
import { KINDS } from "@/mock/seed";
import {
  authorizeTenantAdminOrSelf,
  denyMockCall,
  findRole,
  findSubjectRecord,
  isBindingMember,
  listSubjectGroupIds,
  roleHolds,
  store,
} from "@/mock/store";
import {
  createMockInvalidError,
  isMockTenantOnlyAction,
  readMockSubject,
  wait,
} from "@/mock/utils";

const readKind = (kindName: string, action: Action, resourceId: string) => {
  const wire = MOCK_ACTION_TO_WIRE_MAP[action];
  if (!wire) throw createMockInvalidError(`unknown action ${action}`);
  const kind = KINDS.find((candidate) => candidate.name === kindName);
  if (!kind) throw createMockInvalidError(`unknown kind: ${kindName}`);
  if (kind.retired) throw new ConnectError(`kind retired: ${kindName}`, Code.FailedPrecondition);
  if (!kind.actions.includes(action)) {
    throw createMockInvalidError(`kind does not support action: ${kindName} ${wire}`);
  }
  if (!isMockTenantOnlyAction(action) && !resourceId) {
    throw createMockInvalidError(`resource id required: ${kindName} ${wire}`);
  }
  return kind;
};

const findGrantingBinding = (subject: Subject, kind: Kind, action: Action, resourceId: string) => {
  const groupIds = listSubjectGroupIds(subject);
  const grants = (binding: Binding) =>
    isBindingMember(binding, subject, groupIds) && roleHolds(findRole(binding.role), kind, action);
  const tenantScoped = store.bindings.find(
    (binding) => binding.scope?.scope.case === "tenant" && grants(binding),
  );
  if (tenantScoped || isMockTenantOnlyAction(action)) return tenantScoped;
  return store.bindings.find((binding) => {
    const scope = binding.scope?.scope;
    return (
      scope?.case === "resource" &&
      scope.value.kind === kind.name &&
      scope.value.id === resourceId &&
      grants(binding)
    );
  });
};

const readDenyReason = (subject: Subject) => {
  const record = findSubjectRecord(subject);
  if (!record) return subject.type === SubjectType.USER ? undefined : DenyReason.SUBJECT_UNKNOWN;
  return record.active ? undefined : DenyReason.SUBJECT_INACTIVE;
};

const decide = (subject: Subject, kindName: string, action: Action, resourceId: string) => {
  const kind = readKind(kindName, action, resourceId);
  const subjectReason = readDenyReason(subject);
  const granting =
    subjectReason === undefined
      ? findGrantingBinding(subject, kind, action, resourceId)
      : undefined;
  return create(CheckResponseSchema, {
    allowed: !!granting,
    bindingId: granting?.id ?? "",
    reason: granting ? DenyReason.UNSPECIFIED : (subjectReason ?? DenyReason.NO_BINDING),
    revision: store.revision,
    instanceRevision: MOCK_INSTANCE_REVISION,
  });
};

export const registerAuthorizationServiceMock = ({ service }: ConnectRouter) => {
  service(AuthorizationService, {
    check: async (_request, context) => {
      await wait();
      throw denyMockCall(context);
    },
    checkBatch: async (_request, context) => {
      await wait();
      throw denyMockCall(context);
    },
    explainAccess: async (request, context) => {
      await wait();
      authorizeTenantAdminOrSelf(context, request.tenant, request.subject);
      const subject = readMockSubject(request.subject);
      if (!request.kind !== (request.action === Action.UNSPECIFIED)) {
        throw createMockInvalidError("a decision needs both a kind and an action");
      }
      const record = findSubjectRecord(subject);
      const groupIds = listSubjectGroupIds(subject);
      const bindings = store.bindings
        .filter((binding) => isBindingMember(binding, subject, groupIds))
        .map((binding) =>
          create(EffectiveBindingSchema, {
            binding,
            viaGroupId:
              binding.member?.member.case === "groupId" ? binding.member.member.value : "",
          }),
        );
      return {
        subjectKnown: !!record,
        subject: record,
        groupIds,
        bindings,
        decision: request.kind
          ? decide(subject, request.kind, request.action, request.resourceId)
          : undefined,
        revision: store.revision,
        instanceRevision: MOCK_INSTANCE_REVISION,
      };
    },
  });
};
