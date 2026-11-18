import { create } from "@bufbuild/protobuf";
import type { Transport } from "@connectrpc/connect";
import { createConnectQueryKey, type UseQueryOptions, useQuery } from "@connectrpc/connect-query";

import {
  type ExplainAccessRequest,
  ExplainAccessRequestSchema,
  type ExplainAccessResponse,
} from "@/gen/latchkey/v1/authorization_pb";
import type { Action, Subject } from "@/gen/latchkey/v1/common_pb";
import { AuthorizationService } from "@/gen/latchkey/v1/service_pb";

export interface ExplainAccessCheck {
  kind: string;
  action: Action;
  resourceId: string;
}

export const createExplainAccessInput = (
  tenant: string,
  subject: Subject | undefined,
  check?: ExplainAccessCheck,
) => create(ExplainAccessRequestSchema, { tenant, subject, ...check });

export const createExplainAccessQueryKey = (
  input?: ExplainAccessRequest,
  transport?: Transport,
) => {
  return createConnectQueryKey({
    schema: AuthorizationService.method.explainAccess,
    input,
    transport,
    cardinality: "finite",
  });
};

export const useExplainAccessQuery = ({
  input,
  options = {},
}: {
  input: ExplainAccessRequest;
  options?: UseQueryOptions<
    typeof AuthorizationService.method.explainAccess.output,
    ExplainAccessResponse
  >;
}) => {
  return useQuery(AuthorizationService.method.explainAccess, input, options);
};
