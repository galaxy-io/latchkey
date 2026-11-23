import { type ConnectRouter, createRouterTransport, type Transport } from "@connectrpc/connect";

import { registerAuditServiceMock } from "@/mock/services/audit";
import { registerAuthorizationServiceMock } from "@/mock/services/authorization";
import { registerBindingServiceMock } from "@/mock/services/bindings";
import { registerDomainServiceMock } from "@/mock/services/domain";
import { registerGroupServiceMock } from "@/mock/services/groups";
import { registerRoleServiceMock } from "@/mock/services/roles";
import { registerSubjectServiceMock } from "@/mock/services/subjects";

export const registerLatchkeyMockServices = (router: ConnectRouter) => {
  registerDomainServiceMock(router);
  registerRoleServiceMock(router);
  registerSubjectServiceMock(router);
  registerGroupServiceMock(router);
  registerBindingServiceMock(router);
  registerAuthorizationServiceMock(router);
  registerAuditServiceMock(router);
};

export const createMockTransport = (): Transport =>
  createRouterTransport(registerLatchkeyMockServices);
