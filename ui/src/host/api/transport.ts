import { Code, ConnectError, type Interceptor, type Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

import { startSignIn } from "@/host/auth/oidc";
import { getHostSession } from "@/host/auth/session";
import type { HostOidcConfig } from "@/host/auth/types";
import { HOST_OIDC_CONFIG } from "@/host/utils";

import { createMockTransport } from "@/mock/transport";

import { IS_DEBUG } from "@/constants";

const API_URL: string | undefined = import.meta.env.VITE_API_URL;
const IS_MOCK_API = API_URL === undefined;
const IS_PRODUCTION = import.meta.env.PROD;

const createLoggingInterceptor = (): Interceptor => {
  return (next) => async (req) => {
    console.debug("[Connect-RPC] Request:", {
      service: req.service.typeName,
      method: req.method.name,
      url: req.url,
    });

    try {
      const res = await next(req);
      console.debug("[Connect-RPC] Response:", {
        service: req.service.typeName,
        method: req.method.name,
        status: "success",
      });
      return res;
    } catch (error) {
      console.debug("[Connect-RPC] Error:", {
        service: req.service.typeName,
        method: req.method.name,
        error,
      });
      throw error;
    }
  };
};

const createAuthInterceptor = (oidc: HostOidcConfig): Interceptor => {
  return (next) => async (req) => {
    const session = getHostSession();
    if (session) req.header.set("Authorization", `Bearer ${session.accessToken}`);
    try {
      return await next(req);
    } catch (error) {
      if (ConnectError.from(error).code === Code.Unauthenticated) {
        void startSignIn(oidc, `${window.location.pathname}${window.location.search}`);
      }
      throw error;
    }
  };
};

const DEFAULT_INTERCEPTORS = [
  ...(HOST_OIDC_CONFIG ? [createAuthInterceptor(HOST_OIDC_CONFIG)] : []),
  ...(IS_DEBUG ? [createLoggingInterceptor()] : []),
];

const createTransport = ({
  baseUrl = API_URL ?? "",
  interceptors = DEFAULT_INTERCEPTORS,
  useBinaryFormat = IS_PRODUCTION,
}: {
  baseUrl?: string;
  interceptors?: Interceptor[];
  useBinaryFormat?: boolean;
} = {}): Transport => {
  return createConnectTransport({
    baseUrl,
    useBinaryFormat,
    interceptors,
  });
};

export const transport = IS_MOCK_API ? createMockTransport() : createTransport();
