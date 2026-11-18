import { create } from "@bufbuild/protobuf";
import { type UseQueryOptions, useQuery, useSuspenseQuery } from "@connectrpc/connect-query";

import {
  type ListKindsRequest,
  ListKindsRequestSchema,
  type ListKindsResponse,
} from "@/gen/latchkey/v1/domain_pb";
import { DomainService } from "@/gen/latchkey/v1/service_pb";

import { LIST_ALL_PAGINATION } from "@/api/utils";

export const createListKindsInput = () =>
  create(ListKindsRequestSchema, { includeRetired: true, pagination: LIST_ALL_PAGINATION });

export const useListKindsQuery = ({
  input,
  options = {},
}: {
  input: ListKindsRequest;
  options?: UseQueryOptions<typeof DomainService.method.listKinds.output, ListKindsResponse>;
}) => {
  return useQuery(DomainService.method.listKinds, input, options);
};

export const useSuspenseListKindsQuery = ({ input }: { input: ListKindsRequest }) => {
  return useSuspenseQuery(DomainService.method.listKinds, input);
};
