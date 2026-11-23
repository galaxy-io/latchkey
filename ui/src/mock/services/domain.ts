import type { ConnectRouter } from "@connectrpc/connect";

import { DomainService } from "@/gen/latchkey/v1/service_pb";

import { MOCK_INSTANCE_REVISION } from "@/mock/constants";
import { DOMAINS, KINDS } from "@/mock/seed";
import { denyMockCall } from "@/mock/store";
import { compareMockText, paginate, readMockKindDomain, wait } from "@/mock/utils";

export const registerDomainServiceMock = ({ service }: ConnectRouter) => {
  service(DomainService, {
    listDomains: async (request) => {
      await wait();
      const { page, pagination } = paginate(DOMAINS, request.pagination);
      return { domains: page, pagination, instanceRevision: MOCK_INSTANCE_REVISION };
    },
    listKinds: async (request) => {
      await wait();
      const kinds = KINDS.filter(
        (kind) =>
          (request.includeRetired || !kind.retired) &&
          (!request.domain || readMockKindDomain(kind.name) === request.domain),
      ).sort((a, b) => compareMockText(a.name, b.name));
      const { page, pagination } = paginate(kinds, request.pagination);
      return { kinds: page, pagination, instanceRevision: MOCK_INSTANCE_REVISION };
    },
    registerDomain: async (_request, context) => {
      throw denyMockCall(context);
    },
    retireKind: async (_request, context) => {
      throw denyMockCall(context);
    },
    restoreKind: async (_request, context) => {
      throw denyMockCall(context);
    },
  });
};
