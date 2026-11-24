import type { Transport } from "@connectrpc/connect";
import { createConnectQueryKey, useInfiniteQuery } from "@connectrpc/connect-query";

import type { ListAuditEntriesRequest } from "@/gen/latchkey/v1/audit_pb";
import { AuditService } from "@/gen/latchkey/v1/service_pb";

import { getNextPageParam, INITIAL_PAGE_PARAM, type InfiniteQueryInput } from "@/api/utils";

export const createListAuditEntriesQueryKey = (
  input?: ListAuditEntriesRequest,
  transport?: Transport,
) => {
  return createConnectQueryKey({
    schema: AuditService.method.listAuditEntries,
    input,
    transport,
    cardinality: undefined,
  });
};

export const useListAuditEntriesInfiniteQuery = ({
  input,
}: {
  input: InfiniteQueryInput<typeof AuditService.method.listAuditEntries.input>;
}) => {
  return useInfiniteQuery(
    AuditService.method.listAuditEntries,
    { ...input, pagination: INITIAL_PAGE_PARAM },
    { pageParamKey: "pagination", getNextPageParam, throwOnError: true },
  );
};
