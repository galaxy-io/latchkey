import { create } from "@bufbuild/protobuf";
import { type UseQueryOptions, useQuery, useSuspenseQuery } from "@connectrpc/connect-query";

import {
  type ListDomainsRequest,
  ListDomainsRequestSchema,
  type ListDomainsResponse,
} from "@/gen/latchkey/v1/domain_pb";
import { DomainService } from "@/gen/latchkey/v1/service_pb";

import { LIST_ALL_PAGINATION } from "@/api/utils";

export const createListDomainsInput = () =>
  create(ListDomainsRequestSchema, { pagination: LIST_ALL_PAGINATION });

export const useListDomainsQuery = ({
  input,
  options = {},
}: {
  input: ListDomainsRequest;
  options?: UseQueryOptions<typeof DomainService.method.listDomains.output, ListDomainsResponse>;
}) => {
  return useQuery(DomainService.method.listDomains, input, options);
};

export const useSuspenseListDomainsQuery = ({ input }: { input: ListDomainsRequest }) => {
  return useSuspenseQuery(DomainService.method.listDomains, input);
};
