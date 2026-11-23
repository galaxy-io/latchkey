import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, type ConnectRouter } from "@connectrpc/connect";

import { GroupSchema, GroupSource } from "@/gen/latchkey/v1/groups_pb";
import { GroupService } from "@/gen/latchkey/v1/service_pb";

import { createGroupAuditPayload, createMembersAuditPayload } from "@/mock/payloads";
import {
  authorizeTenantAdmin,
  checkGroupName,
  findGroup,
  findManualGroup,
  findSubject,
  isGroupBound,
  listGroupMemberKeys,
  recordAudit,
  store,
} from "@/mock/store";
import {
  compareMockSubjects,
  compareMockText,
  paginate,
  readMockSubject,
  wait,
} from "@/mock/utils";

import { formatSubjectKey, parseSubjectKey } from "@/utils/subjects";

export const registerGroupServiceMock = ({ service }: ConnectRouter) => {
  service(GroupService, {
    listGroups: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const term = request.search.trim().toLowerCase();
      const groups = store.groups
        .filter((group) => !term || group.name.toLowerCase().includes(term))
        .sort(
          (a, b) =>
            Number(b.source === GroupSource.BUILTIN) - Number(a.source === GroupSource.BUILTIN) ||
            compareMockText(a.name.toLowerCase(), b.name.toLowerCase()) ||
            compareMockText(a.id, b.id),
        );
      const { page, pagination } = paginate(groups, request.pagination);
      return { groups: page, pagination, revision: store.revision };
    },
    createGroup: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      checkGroupName(request.name);
      const group = create(GroupSchema, {
        id: crypto.randomUUID(),
        name: request.name,
        source: GroupSource.MANUAL,
      });
      store.groups = [...store.groups, group];
      return {
        group,
        revision: recordAudit("group.create", undefined, createGroupAuditPayload(group)),
      };
    },
    updateGroup: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const before = findManualGroup(request.groupId);
      if (request.name === before.name) return { group: before, revision: store.revision };
      checkGroupName(request.name);
      const group = create(GroupSchema, { ...before, name: request.name });
      store.groups = store.groups.map((g) => (g.id === group.id ? group : g));
      return {
        group,
        revision: recordAudit(
          "group.rename",
          createGroupAuditPayload(before),
          createGroupAuditPayload(group),
        ),
      };
    },
    deleteGroup: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const group = findManualGroup(request.groupId);
      if (isGroupBound(group.id)) {
        throw new ConnectError(`group "${group.name}" has bindings`, Code.FailedPrecondition);
      }
      store.groups = store.groups.filter((g) => g.id !== group.id);
      delete store.memberships[group.id];
      return { revision: recordAudit("group.delete", createGroupAuditPayload(group)) };
    },
    addMembers: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const subjects = request.subjects.map(readMockSubject);
      const group = findManualGroup(request.groupId);
      for (const subject of subjects) findSubject(subject);
      const keys = new Set(store.memberships[group.id] ?? []);
      const added = subjects.filter((subject) => {
        const key = formatSubjectKey(subject);
        if (keys.has(key)) return false;
        keys.add(key);
        return true;
      });
      if (added.length === 0) return { revision: store.revision };
      store.memberships[group.id] = [...keys];
      return {
        revision: recordAudit(
          "group.members",
          undefined,
          createMembersAuditPayload(group.id, "added", added),
        ),
      };
    },
    removeMembers: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const subjects = request.subjects.map(readMockSubject);
      const group = findManualGroup(request.groupId);
      const keys = new Set(store.memberships[group.id] ?? []);
      const removed = subjects.filter((subject) => keys.delete(formatSubjectKey(subject)));
      if (removed.length === 0) return { revision: store.revision };
      store.memberships[group.id] = [...keys];
      return {
        revision: recordAudit(
          "group.members",
          undefined,
          createMembersAuditPayload(group.id, "removed", removed),
        ),
      };
    },
    listMembers: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const group = findGroup(request.groupId);
      const subjects = listGroupMemberKeys(group.id)
        .flatMap((key) => parseSubjectKey(key) ?? [])
        .sort(compareMockSubjects);
      const { page, pagination } = paginate(subjects, request.pagination);
      return { subjects: page, pagination, revision: store.revision };
    },
  });
};
