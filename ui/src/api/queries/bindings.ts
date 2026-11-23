import { create } from "@bufbuild/protobuf";
import type { Transport } from "@connectrpc/connect";
import {
  createConnectQueryKey,
  type UseMutationOptions,
  type UseQueryOptions,
  useMutation,
  useQuery,
  useSuspenseQuery,
  useTransport,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import {
  type ListBindingsRequest,
  ListBindingsRequestSchema,
  type ListBindingsResponse,
} from "@/gen/latchkey/v1/bindings_pb";
import type { Member } from "@/gen/latchkey/v1/common_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";
import { BindingService } from "@/gen/latchkey/v1/service_pb";

import { createListAuditEntriesQueryKey } from "@/api/queries/audit";
import { createExplainAccessQueryKey } from "@/api/queries/authorization";
import { invalidateQueryKeys, LIST_ALL_PAGINATION } from "@/api/utils";

export const createListBindingsInput = (
  tenant: string,
  filter: { member?: Member; role?: Role["name"] } = {},
) => create(ListBindingsRequestSchema, { tenant, ...filter, pagination: LIST_ALL_PAGINATION });

const createListBindingsQueryKey = (input?: ListBindingsRequest, transport?: Transport) => {
  return createConnectQueryKey({
    schema: BindingService.method.listBindings,
    input,
    transport,
    cardinality: undefined,
  });
};

const useBindingWriteSettled = () => {
  const queryClient = useQueryClient();
  const transport = useTransport();
  return () =>
    invalidateQueryKeys(queryClient, [
      createListBindingsQueryKey(undefined, transport),
      createExplainAccessQueryKey(undefined, transport),
      createListAuditEntriesQueryKey(undefined, transport),
    ]);
};

export const useListBindingsQuery = ({
  input,
  options = {},
}: {
  input: ListBindingsRequest;
  options?: UseQueryOptions<typeof BindingService.method.listBindings.output, ListBindingsResponse>;
}) => {
  return useQuery(BindingService.method.listBindings, input, options);
};

export const useSuspenseListBindingsQuery = ({ input }: { input: ListBindingsRequest }) => {
  return useSuspenseQuery(BindingService.method.listBindings, input);
};

export const useCreateBindingMutation = (
  options: UseMutationOptions<
    typeof BindingService.method.createBinding.input,
    typeof BindingService.method.createBinding.output
  > = {},
) => {
  const handleSettled = useBindingWriteSettled();
  return useMutation(BindingService.method.createBinding, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useDeleteBindingMutation = (
  options: UseMutationOptions<
    typeof BindingService.method.deleteBinding.input,
    typeof BindingService.method.deleteBinding.output
  > = {},
) => {
  const handleSettled = useBindingWriteSettled();
  return useMutation(BindingService.method.deleteBinding, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};
