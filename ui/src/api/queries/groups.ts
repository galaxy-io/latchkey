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
  type Group,
  type ListGroupsRequest,
  ListGroupsRequestSchema,
  type ListGroupsResponse,
  type ListMembersRequest,
  ListMembersRequestSchema,
  type ListMembersResponse,
} from "@/gen/latchkey/v1/groups_pb";
import { GroupService } from "@/gen/latchkey/v1/service_pb";

import { createListAuditEntriesQueryKey } from "@/api/queries/audit";
import { createExplainAccessQueryKey } from "@/api/queries/authorization";
import { invalidateQueryKeys, LIST_ALL_PAGINATION } from "@/api/utils";

export const createListGroupsInput = (tenant: string) =>
  create(ListGroupsRequestSchema, { tenant, pagination: LIST_ALL_PAGINATION });

export const createListMembersInput = (
  tenant: string,
  groupId: Group["id"],
  pageSize = LIST_ALL_PAGINATION.pageSize,
) => create(ListMembersRequestSchema, { tenant, groupId, pagination: { pageSize } });

const createListGroupsQueryKey = (input?: ListGroupsRequest, transport?: Transport) => {
  return createConnectQueryKey({
    schema: GroupService.method.listGroups,
    input,
    transport,
    cardinality: "finite",
  });
};

export const createListMembersQueryKey = (input?: ListMembersRequest, transport?: Transport) => {
  return createConnectQueryKey({
    schema: GroupService.method.listMembers,
    input,
    transport,
    cardinality: "finite",
  });
};

const useGroupWriteSettled = () => {
  const queryClient = useQueryClient();
  const transport = useTransport();
  return () =>
    invalidateQueryKeys(queryClient, [
      createListGroupsQueryKey(undefined, transport),
      createListMembersQueryKey(undefined, transport),
      createExplainAccessQueryKey(undefined, transport),
      createListAuditEntriesQueryKey(undefined, transport),
    ]);
};

export const useListGroupsQuery = ({
  input,
  options = {},
}: {
  input: ListGroupsRequest;
  options?: UseQueryOptions<typeof GroupService.method.listGroups.output, ListGroupsResponse>;
}) => {
  return useQuery(GroupService.method.listGroups, input, options);
};

export const useSuspenseListGroupsQuery = ({ input }: { input: ListGroupsRequest }) => {
  return useSuspenseQuery(GroupService.method.listGroups, input);
};

export const useListMembersQuery = ({
  input,
  options = {},
}: {
  input: ListMembersRequest;
  options?: UseQueryOptions<typeof GroupService.method.listMembers.output, ListMembersResponse>;
}) => {
  return useQuery(GroupService.method.listMembers, input, options);
};

export const useCreateGroupMutation = (
  options: UseMutationOptions<
    typeof GroupService.method.createGroup.input,
    typeof GroupService.method.createGroup.output
  > = {},
) => {
  const handleSettled = useGroupWriteSettled();
  return useMutation(GroupService.method.createGroup, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useUpdateGroupMutation = (
  options: UseMutationOptions<
    typeof GroupService.method.updateGroup.input,
    typeof GroupService.method.updateGroup.output
  > = {},
) => {
  const handleSettled = useGroupWriteSettled();
  return useMutation(GroupService.method.updateGroup, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useDeleteGroupMutation = (
  options: UseMutationOptions<
    typeof GroupService.method.deleteGroup.input,
    typeof GroupService.method.deleteGroup.output
  > = {},
) => {
  const handleSettled = useGroupWriteSettled();
  return useMutation(GroupService.method.deleteGroup, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useAddMembersMutation = (
  options: UseMutationOptions<
    typeof GroupService.method.addMembers.input,
    typeof GroupService.method.addMembers.output
  > = {},
) => {
  const handleSettled = useGroupWriteSettled();
  return useMutation(GroupService.method.addMembers, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useRemoveMembersMutation = (
  options: UseMutationOptions<
    typeof GroupService.method.removeMembers.input,
    typeof GroupService.method.removeMembers.output
  > = {},
) => {
  const handleSettled = useGroupWriteSettled();
  return useMutation(GroupService.method.removeMembers, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};
