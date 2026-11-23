import { HOST_AUTH_DEFAULT_SUBJECT_CLAIM } from "@/host/auth/constants";
import type { HostOidcConfig } from "@/host/auth/types";
import { HOST_RUNTIME_CONFIG_ELEMENT_ID } from "@/host/constants";
import { type HostRuntimeConfig, hostRuntimeConfigSchema } from "@/host/schemas";

const getHostRuntimeConfig = (): HostRuntimeConfig => {
  try {
    return hostRuntimeConfigSchema.parse(
      JSON.parse(document.getElementById(HOST_RUNTIME_CONFIG_ELEMENT_ID)?.textContent ?? "{}"),
    );
  } catch {
    return {};
  }
};

const getHostOidcConfig = (): HostOidcConfig | undefined => {
  const oidc = getHostRuntimeConfig().oidc ?? {
    issuer: import.meta.env.VITE_LATCHKEY_OIDC_ISSUER ?? "",
    clientId: import.meta.env.VITE_LATCHKEY_OIDC_CLIENT_ID ?? "",
    tenantClaim: import.meta.env.VITE_LATCHKEY_OIDC_TENANT_CLAIM ?? "",
    subjectClaim: import.meta.env.VITE_LATCHKEY_OIDC_SUBJECT_CLAIM,
    audience: import.meta.env.VITE_LATCHKEY_OIDC_AUDIENCE,
  };
  if (!oidc.issuer || !oidc.clientId || !oidc.tenantClaim) return undefined;
  return { ...oidc, subjectClaim: oidc.subjectClaim || HOST_AUTH_DEFAULT_SUBJECT_CLAIM };
};

export const HOST_OIDC_CONFIG = getHostOidcConfig();
