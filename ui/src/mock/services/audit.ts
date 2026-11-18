import { timestampMs } from "@bufbuild/protobuf/wkt";
import type { ConnectRouter } from "@connectrpc/connect";

import { AuditService } from "@/gen/latchkey/v1/service_pb";

import { authorizeTenantAdmin, denyMockCall, store } from "@/mock/store";
import { createMockPageResponse, readMockPage, wait } from "@/mock/utils";

export const registerAuditServiceMock = ({ service }: ConnectRouter) => {
  service(AuditService, {
    listAuditEntries: async (request, context) => {
      await wait();
      if (!request.tenant) throw denyMockCall(context);
      authorizeTenantAdmin(context, request.tenant);
      const { offset, size } = readMockPage(request.pagination);
      const since = request.since ? timestampMs(request.since) : undefined;
      const entries = store.audit.filter(
        (entry) =>
          entry.tenant === request.tenant &&
          (!request.actor || entry.actor === request.actor) &&
          (!request.entity || entry.operation.split(".")[0] === request.entity) &&
          (since === undefined || (!!entry.createdAt && timestampMs(entry.createdAt) >= since)),
      );
      const total = entries.length;
      const start = Math.min(offset, total);
      return {
        entries: entries.slice(start, start + size),
        pagination: createMockPageResponse(start, size, total),
      };
    },
  });
};
