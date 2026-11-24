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
  type GetRoleRequest,
  GetRoleRequestSchema,
  type GetRoleResponse,
  type ListRolesRequest,
  ListRolesRequestSchema,
  type ListRolesResponse,
  type Role,
} from "@/gen/latchkey/v1/roles_pb";
import { RoleService } from "@/gen/latchkey/v1/service_pb";

import { createListAuditEntriesQueryKey } from "@/api/queries/audit";
import { createExplainAccessQueryKey } from "@/api/queries/authorization";
import { invalidateQueryKeys, LIST_ALL_PAGINATION } from "@/api/utils";

export const createListRolesInput = (tenant: string) =>
  create(ListRolesRequestSchema, { tenant, pagination: LIST_ALL_PAGINATION });

export const createGetRoleInput = (tenant: string, role: Role["name"]) =>
  create(GetRoleRequestSchema, { tenant, role });

const createListRolesQueryKey = (input?: ListRolesRequest, transport?: Transport) => {
  return createConnectQueryKey({
    schema: RoleService.method.listRoles,
    input,
    transport,
    cardinality: "finite",
  });
};

const createGetRoleQueryKey = (input?: GetRoleRequest, transport?: Transport) => {
  return createConnectQueryKey({
    schema: RoleService.method.getRole,
    input,
    transport,
    cardinality: "finite",
  });
};

const useRoleWriteSettled = () => {
  const queryClient = useQueryClient();
  const transport = useTransport();
  return () =>
    invalidateQueryKeys(queryClient, [
      createListRolesQueryKey(undefined, transport),
      createGetRoleQueryKey(undefined, transport),
      createExplainAccessQueryKey(undefined, transport),
      createListAuditEntriesQueryKey(undefined, transport),
    ]);
};

export const useListRolesQuery = ({
  input,
  options = {},
}: {
  input: ListRolesRequest;
  options?: UseQueryOptions<typeof RoleService.method.listRoles.output, ListRolesResponse>;
}) => {
  return useQuery(RoleService.method.listRoles, input, options);
};

export const useSuspenseListRolesQuery = ({ input }: { input: ListRolesRequest }) => {
  return useSuspenseQuery(RoleService.method.listRoles, input);
};

export const useGetRoleQuery = ({
  input,
  options = {},
}: {
  input: GetRoleRequest;
  options?: UseQueryOptions<typeof RoleService.method.getRole.output, GetRoleResponse>;
}) => {
  return useQuery(RoleService.method.getRole, input, options);
};

export const useCreateRoleMutation = (
  options: UseMutationOptions<
    typeof RoleService.method.createRole.input,
    typeof RoleService.method.createRole.output
  > = {},
) => {
  const handleSettled = useRoleWriteSettled();
  return useMutation(RoleService.method.createRole, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useUpdateRoleMutation = (
  options: UseMutationOptions<
    typeof RoleService.method.updateRole.input,
    typeof RoleService.method.updateRole.output
  > = {},
) => {
  const handleSettled = useRoleWriteSettled();
  return useMutation(RoleService.method.updateRole, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useDeleteRoleMutation = (
  options: UseMutationOptions<
    typeof RoleService.method.deleteRole.input,
    typeof RoleService.method.deleteRole.output
  > = {},
) => {
  const handleSettled = useRoleWriteSettled();
  return useMutation(RoleService.method.deleteRole, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};
