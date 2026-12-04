import { create } from "@bufbuild/protobuf";
import type { Transport } from "@connectrpc/connect";
import {
  createConnectQueryKey,
  type UseMutationOptions,
  type UseQueryOptions,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useSuspenseQuery,
  useTransport,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import type { Subject } from "@/gen/latchkey/v1/common_pb";
import { SubjectService } from "@/gen/latchkey/v1/service_pb";
import {
  type GetSubjectRequest,
  GetSubjectRequestSchema,
  type GetSubjectResponse,
  type ListSubjectsRequest,
  ListSubjectsRequestSchema,
  type ListSubjectsResponse,
} from "@/gen/latchkey/v1/subjects_pb";

import type { ListSearchParams } from "@/module/schemas";

import { createListAuditEntriesQueryKey } from "@/api/queries/audit";
import { createExplainAccessQueryKey } from "@/api/queries/authorization";
import { createListMembersQueryKey } from "@/api/queries/groups";
import {
  createListSearchInput,
  getNextPageParam,
  INITIAL_PAGE_PARAM,
  type InfiniteQueryInput,
  invalidateQueryKeys,
  LIST_ALL_PAGINATION,
} from "@/api/utils";

export const createListSubjectsInput = (tenant: string) =>
  create(ListSubjectsRequestSchema, { tenant, pagination: LIST_ALL_PAGINATION });

export const createSearchSubjectsInput = (tenant: string, search: ListSearchParams) => ({
  tenant,
  ...createListSearchInput(search),
});

export const createGetSubjectInput = (tenant: string, subject: Subject | undefined) =>
  create(GetSubjectRequestSchema, { tenant, subject });

const createListSubjectsQueryKey = (input?: ListSubjectsRequest, transport?: Transport) => {
  return createConnectQueryKey({
    schema: SubjectService.method.listSubjects,
    input,
    transport,
    cardinality: undefined,
  });
};

const createGetSubjectQueryKey = (input?: GetSubjectRequest, transport?: Transport) => {
  return createConnectQueryKey({
    schema: SubjectService.method.getSubject,
    input,
    transport,
    cardinality: "finite",
  });
};

const useSubjectWriteSettled = () => {
  const queryClient = useQueryClient();
  const transport = useTransport();
  return () =>
    invalidateQueryKeys(queryClient, [
      createListSubjectsQueryKey(undefined, transport),
      createGetSubjectQueryKey(undefined, transport),
      createListMembersQueryKey(undefined, transport),
      createExplainAccessQueryKey(undefined, transport),
      createListAuditEntriesQueryKey(undefined, transport),
    ]);
};

export const useListSubjectsQuery = ({
  input,
  options = {},
}: {
  input: ListSubjectsRequest;
  options?: UseQueryOptions<typeof SubjectService.method.listSubjects.output, ListSubjectsResponse>;
}) => {
  return useQuery(SubjectService.method.listSubjects, input, options);
};

export const useSuspenseListSubjectsQuery = ({ input }: { input: ListSubjectsRequest }) => {
  return useSuspenseQuery(SubjectService.method.listSubjects, input);
};

export const useListSubjectsInfiniteQuery = ({
  input,
}: {
  input: InfiniteQueryInput<typeof SubjectService.method.listSubjects.input>;
}) => {
  return useInfiniteQuery(
    SubjectService.method.listSubjects,
    { ...input, pagination: INITIAL_PAGE_PARAM },
    { pageParamKey: "pagination", getNextPageParam, throwOnError: true },
  );
};

export const useGetSubjectQuery = ({
  input,
  options = {},
}: {
  input: GetSubjectRequest;
  options?: UseQueryOptions<typeof SubjectService.method.getSubject.output, GetSubjectResponse>;
}) => {
  return useQuery(SubjectService.method.getSubject, input, options);
};

export const useAddSubjectMutation = (
  options: UseMutationOptions<
    typeof SubjectService.method.addSubject.input,
    typeof SubjectService.method.addSubject.output
  > = {},
) => {
  const handleSettled = useSubjectWriteSettled();
  return useMutation(SubjectService.method.addSubject, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useUpdateSubjectMutation = (
  options: UseMutationOptions<
    typeof SubjectService.method.updateSubject.input,
    typeof SubjectService.method.updateSubject.output
  > = {},
) => {
  const handleSettled = useSubjectWriteSettled();
  return useMutation(SubjectService.method.updateSubject, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};

export const useSetSubjectActiveMutation = (
  options: UseMutationOptions<
    typeof SubjectService.method.setSubjectActive.input,
    typeof SubjectService.method.setSubjectActive.output
  > = {},
) => {
  const handleSettled = useSubjectWriteSettled();
  return useMutation(SubjectService.method.setSubjectActive, {
    ...options,
    onSettled: (...args) => {
      handleSettled();
      return options.onSettled?.(...args);
    },
  });
};
