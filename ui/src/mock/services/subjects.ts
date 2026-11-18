import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, type ConnectRouter } from "@connectrpc/connect";

import { SubjectService } from "@/gen/latchkey/v1/service_pb";
import { SubjectRecordSchema, SubjectSource } from "@/gen/latchkey/v1/subjects_pb";

import { createSubjectAuditPayload } from "@/mock/payloads";
import {
  authorizeTenantAdmin,
  findSubject,
  findSubjectRecord,
  isSyncedSubject,
  recordAudit,
  store,
} from "@/mock/store";
import {
  compareMockSubjects,
  compareMockText,
  createMockInvalidError,
  paginate,
  readMockSubject,
  wait,
} from "@/mock/utils";

import { formatSubjectKey } from "@/utils/subjects";

export const registerSubjectServiceMock = ({ service }: ConnectRouter) => {
  service(SubjectService, {
    listSubjects: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const term = request.search.trim().toLowerCase();
      const subjects = store.subjects
        .filter(
          (record) =>
            !term ||
            [record.subject?.id, record.displayName, record.email].some((value) =>
              value?.toLowerCase().includes(term),
            ),
        )
        .sort(
          (a, b) =>
            compareMockText(
              (a.displayName || a.subject?.id || "").toLowerCase(),
              (b.displayName || b.subject?.id || "").toLowerCase(),
            ) || compareMockSubjects(a.subject, b.subject),
        );
      const { page, pagination } = paginate(subjects, request.pagination);
      return { subjects: page, pagination, revision: store.revision };
    },
    getSubject: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const subject = readMockSubject(request.subject);
      return { subject: findSubject(subject), revision: store.revision };
    },
    addSubject: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const subject = readMockSubject(request.subject);
      if (!subject.id) throw createMockInvalidError(`subject ${formatSubjectKey(subject)}`);
      if (findSubjectRecord(subject)) {
        throw new ConnectError(`subject ${formatSubjectKey(subject)}`, Code.AlreadyExists);
      }
      const record = create(SubjectRecordSchema, {
        subject,
        source: SubjectSource.MANUAL,
        active: true,
        displayName: request.displayName,
        email: request.email,
      });
      store.subjects = [...store.subjects, record];
      return {
        subject: record,
        revision: recordAudit("subject.create", undefined, createSubjectAuditPayload(record)),
      };
    },
    setSubjectActive: async (request, context) => {
      await wait();
      authorizeTenantAdmin(context, request.tenant);
      const before = findSubject(readMockSubject(request.subject));
      if (isSyncedSubject(before)) {
        throw new ConnectError(
          `subject ${formatSubjectKey(before.subject)} is synced from the directory`,
          Code.FailedPrecondition,
        );
      }
      if (before.active === request.active) return { subject: before, revision: store.revision };
      const record = create(SubjectRecordSchema, { ...before, active: request.active });
      store.subjects = store.subjects.map((r) => (r === before ? record : r));
      return {
        subject: record,
        revision: recordAudit(
          "subject.update",
          createSubjectAuditPayload(before),
          createSubjectAuditPayload(record),
        ),
      };
    },
  });
};
