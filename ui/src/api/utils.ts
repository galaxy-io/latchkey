import type { DescMessage, MessageInitShape } from "@bufbuild/protobuf";
import type { QueryClient, QueryKey } from "@tanstack/react-query";

import type { PaginationRequestSchema, PaginationResponse } from "@/gen/latchkey/v1/pagination_pb";

import type { ListSearchParams } from "@/module/schemas";

const DEFAULT_PAGE_SIZE = 25;
const LIST_ALL_PAGE_SIZE = 1000;
const MAX_LIST_SEARCH_LENGTH = 256;

export const INITIAL_PAGE_PARAM: MessageInitShape<typeof PaginationRequestSchema> = {
  pageSize: DEFAULT_PAGE_SIZE,
};

export const LIST_ALL_PAGINATION: MessageInitShape<typeof PaginationRequestSchema> = {
  pageSize: LIST_ALL_PAGE_SIZE,
};

export const getNextPageParam = (lastPage: { pagination?: PaginationResponse }) =>
  lastPage.pagination?.nextCursor
    ? { pageSize: DEFAULT_PAGE_SIZE, cursor: lastPage.pagination.nextCursor }
    : undefined;

export type InfiniteQueryInput<I extends DescMessage> = Omit<
  MessageInitShape<I>,
  "pagination" | "$typeName"
>;

export const createListSearchInput = ({ q }: ListSearchParams) => ({
  search: q?.trim().slice(0, MAX_LIST_SEARCH_LENGTH) ?? "",
});

export const invalidateQueryKeys = (queryClient: QueryClient, queryKeys: QueryKey[]) => {
  for (const queryKey of queryKeys) {
    void queryClient.invalidateQueries({ queryKey });
  }
};
