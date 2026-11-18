import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";

import { type Action, type Kind, type Subject, SubjectType } from "@/gen/latchkey/v1/common_pb";
import {
  type PaginationRequest,
  type PaginationResponse,
  PaginationResponseSchema,
} from "@/gen/latchkey/v1/pagination_pb";
import { type Permission, PermissionSchema } from "@/gen/latchkey/v1/roles_pb";

import {
  MOCK_ACTION_TO_WIRE_MAP,
  MOCK_DEFAULT_PAGE_SIZE,
  MOCK_KIND_WILDCARD_SUFFIX,
  MOCK_LATENCY_MS,
  MOCK_MAX_CURSOR_OFFSET,
  MOCK_MAX_PAGE_SIZE,
  MOCK_RESTRICTED_DOMAIN,
  MOCK_SUBJECT_TYPE_TO_WIRE_MAP,
  MOCK_TENANT_ONLY_ACTIONS,
} from "@/mock/constants";

export const wait = () => new Promise<void>((resolve) => setTimeout(resolve, MOCK_LATENCY_MS));

export const createMockInvalidError = (message: string) =>
  new ConnectError(message, Code.InvalidArgument);

export const compareMockText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

const encodeMockCursor = (offset: number) => btoa(String(offset));

const decodeMockCursor = (cursor: string | undefined) => {
  if (!cursor) return 0;
  let decoded: string;
  try {
    decoded = atob(cursor);
  } catch {
    throw createMockInvalidError("invalid cursor");
  }
  const offset = /^[+-]?\d+$/.test(decoded) ? Number(decoded) : Number.NaN;
  if (!(offset >= 0 && offset <= MOCK_MAX_CURSOR_OFFSET)) {
    throw createMockInvalidError("invalid cursor");
  }
  return offset;
};

export const readMockPage = (pagination: PaginationRequest | undefined) => ({
  offset: decodeMockCursor(pagination?.cursor),
  size:
    (pagination?.pageSize ?? 0) > 0
      ? Math.min(pagination?.pageSize ?? 0, MOCK_MAX_PAGE_SIZE)
      : MOCK_DEFAULT_PAGE_SIZE,
});

export const createMockPageResponse = (
  offset: number,
  size: number,
  total: number,
): PaginationResponse =>
  create(PaginationResponseSchema, {
    total,
    previousCursor:
      offset > 0 ? encodeMockCursor(Math.max(Math.min(offset, total) - size, 0)) : undefined,
    nextCursor: offset + size < total ? encodeMockCursor(offset + size) : undefined,
  });

export const paginate = <T>(
  items: T[],
  pagination: PaginationRequest | undefined,
): { page: T[]; pagination: PaginationResponse } => {
  const total = items.length;
  if (!pagination) return { page: items, pagination: createMockPageResponse(0, total, total) };
  const { offset: requested, size } = readMockPage(pagination);
  const offset = Math.min(requested, total);
  return {
    page: items.slice(offset, offset + size),
    pagination: createMockPageResponse(offset, size, total),
  };
};

export const readMockSubject = (subject: Subject | undefined): Subject => {
  if (!subject || subject.type === SubjectType.UNSPECIFIED) {
    throw createMockInvalidError(`subject "${subject?.id ?? ""}" needs a type, user or service`);
  }
  return subject;
};

export const compareMockSubjects = (a: Subject | undefined, b: Subject | undefined) =>
  compareMockText(
    MOCK_SUBJECT_TYPE_TO_WIRE_MAP[a?.type ?? SubjectType.UNSPECIFIED],
    MOCK_SUBJECT_TYPE_TO_WIRE_MAP[b?.type ?? SubjectType.UNSPECIFIED],
  ) || compareMockText(a?.id ?? "", b?.id ?? "");

export const readMockKindDomain = (kindName: string) => kindName.split(".")[0] ?? "";

export const readMockPatternDomain = (pattern: string) =>
  pattern.endsWith(MOCK_KIND_WILDCARD_SUFFIX)
    ? pattern.slice(0, -MOCK_KIND_WILDCARD_SUFFIX.length)
    : undefined;

export const isMockRestrictedKind = (kind: Kind) =>
  kind.adminOnly || readMockKindDomain(kind.name) === MOCK_RESTRICTED_DOMAIN;

export const isMockTenantOnlyAction = (action: Action) => MOCK_TENANT_ONLY_ACTIONS.includes(action);

export const matchesMockKindPattern = (pattern: string, kindName: string) => {
  const domain = readMockPatternDomain(pattern);
  return domain === undefined ? pattern === kindName : kindName.startsWith(`${domain}.`);
};

export const normalizeMockPermissions = (permissions: Permission[]): Permission[] =>
  [...permissions]
    .sort(
      (a, b) =>
        compareMockText(a.kindPattern, b.kindPattern) ||
        compareMockText(MOCK_ACTION_TO_WIRE_MAP[a.action], MOCK_ACTION_TO_WIRE_MAP[b.action]),
    )
    .filter(
      (permission, index, sorted) =>
        index === 0 ||
        permission.kindPattern !== sorted[index - 1]?.kindPattern ||
        permission.action !== sorted[index - 1]?.action,
    )
    .map(({ kindPattern, action }) => create(PermissionSchema, { kindPattern, action }));

export const isSameMockSubject = (a: Subject | undefined, b: Subject | undefined) =>
  !!a && !!b && a.type === b.type && a.id === b.id;
