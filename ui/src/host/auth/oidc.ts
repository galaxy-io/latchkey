import {
  HOST_AUTH_ATTEMPT_STORAGE_KEY,
  HOST_AUTH_CALLBACK_PATH,
  HOST_AUTH_OFFLINE_SCOPE,
  HOST_AUTH_REDIRECT_PENDING,
  HOST_AUTH_REFRESH_GRANT,
  HOST_AUTH_REVOKE_TIMEOUT_MS,
  HOST_AUTH_SCOPES,
} from "@/host/auth/constants";
import {
  clearHostSession,
  getHostRefreshToken,
  getHostSession,
  setHostSession,
} from "@/host/auth/session";
import type { HostOidcConfig, HostSession, HostSignInAttempt } from "@/host/auth/types";
import {
  createCodeChallenge,
  createRandomString,
  decodeJwtClaims,
  getReturnToPath,
  readStringClaim,
} from "@/host/auth/utils";

interface OidcDiscovery {
  authorization_endpoint: string;
  token_endpoint: string;
  end_session_endpoint?: string;
  revocation_endpoint?: string;
  scopes_supported?: string[];
}

interface OidcTokenResponse {
  access_token: string;
  id_token?: string;
  refresh_token?: string;
  expires_in?: number;
}

const DEFAULT_TOKEN_LIFETIME_S = 300;

let discovery: Promise<OidcDiscovery> | undefined;
let pendingSignIn: Promise<void> | undefined;
let pendingRefresh: Promise<HostSession | undefined> | undefined;
let isSigningOut = false;

const discover = (config: HostOidcConfig) => {
  discovery ??= fetch(`${config.issuer.replace(/\/$/, "")}/.well-known/openid-configuration`)
    .then((response) => {
      if (!response.ok) throw new Error(`Identity provider discovery failed: ${response.status}`);
      return response.json() as Promise<OidcDiscovery>;
    })
    .catch((error: unknown) => {
      discovery = undefined;
      throw error;
    });
  return discovery;
};

const getRedirectUri = () => `${window.location.origin}${HOST_AUTH_CALLBACK_PATH}`;

const canRefresh = ({ scopes_supported }: OidcDiscovery) =>
  scopes_supported?.includes(HOST_AUTH_OFFLINE_SCOPE) ?? false;

const redirectToSignIn = async (config: HostOidcConfig, returnTo: string, offline = true) => {
  const discovered = await discover(config);
  const attempt: HostSignInAttempt = {
    state: createRandomString(),
    verifier: createRandomString(48),
    returnTo: getReturnToPath(returnTo),
    offline: offline && canRefresh(discovered),
  };
  sessionStorage.setItem(HOST_AUTH_ATTEMPT_STORAGE_KEY, JSON.stringify(attempt));
  const url = new URL(discovered.authorization_endpoint);
  url.search = new URLSearchParams({
    response_type: "code",
    client_id: config.clientId,
    redirect_uri: getRedirectUri(),
    scope: attempt.offline ? `${HOST_AUTH_SCOPES} ${HOST_AUTH_OFFLINE_SCOPE}` : HOST_AUTH_SCOPES,
    state: attempt.state,
    code_challenge: await createCodeChallenge(attempt.verifier),
    code_challenge_method: "S256",
    ...(config.audience ? { audience: config.audience } : {}),
  }).toString();
  if (isSigningOut) return;
  window.location.assign(url.href);
};

export const startSignIn = (config: HostOidcConfig, returnTo: string) => {
  if (isSigningOut) return HOST_AUTH_REDIRECT_PENDING;
  pendingSignIn ??= redirectToSignIn(config, returnTo).catch((error: unknown) => {
    pendingSignIn = undefined;
    throw error;
  });
  return pendingSignIn;
};

const takeSignInAttempt = (): HostSignInAttempt | undefined => {
  const raw = sessionStorage.getItem(HOST_AUTH_ATTEMPT_STORAGE_KEY);
  sessionStorage.removeItem(HOST_AUTH_ATTEMPT_STORAGE_KEY);
  try {
    return raw ? (JSON.parse(raw) as HostSignInAttempt) : undefined;
  } catch {
    return undefined;
  }
};

const requestTokens = async (config: HostOidcConfig, body: Record<string, string>) => {
  const { token_endpoint } = await discover(config);
  const response = await fetch(token_endpoint, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ ...body, client_id: config.clientId }),
  });
  if (!response.ok)
    throw new Error(`The identity provider refused the sign-in: ${response.status}`);
  return (await response.json()) as OidcTokenResponse;
};

const createHostSession = (
  config: HostOidcConfig,
  tokens: OidcTokenResponse,
  refreshToken?: string,
): HostSession => {
  const claims = decodeJwtClaims(tokens.access_token);
  const profile = tokens.id_token ? decodeJwtClaims(tokens.id_token) : claims;
  const tenant = readStringClaim(claims, config.tenantClaim);
  const subjectId = readStringClaim(claims, config.subjectClaim);
  if (!tenant || !subjectId) {
    throw new Error(`The token names no tenant in its ${config.tenantClaim} claim, or no subject.`);
  }
  return {
    accessToken: tokens.access_token,
    expiresAt: Date.now() + (tokens.expires_in ?? DEFAULT_TOKEN_LIFETIME_S) * 1000,
    tenant,
    subjectId,
    name: readStringClaim(profile, "name") ?? readStringClaim(profile, "preferred_username"),
    email: readStringClaim(profile, "email"),
    refreshToken: tokens.refresh_token ?? refreshToken,
  };
};

export const completeSignIn = async (config: HostOidcConfig, search: URLSearchParams) => {
  const attempt = takeSignInAttempt();
  const error = search.get("error");
  if (error === "invalid_scope" && attempt?.offline && search.get("state") === attempt.state) {
    await redirectToSignIn(config, attempt.returnTo, false);
    return HOST_AUTH_REDIRECT_PENDING;
  }
  if (error) throw new Error(search.get("error_description") ?? error);
  const code = search.get("code");
  if (!attempt || !code || search.get("state") !== attempt.state) {
    throw new Error("This sign-in link is stale or was not started here. Sign in again.");
  }
  const tokens = await requestTokens(config, {
    grant_type: "authorization_code",
    code,
    redirect_uri: getRedirectUri(),
    code_verifier: attempt.verifier,
  });
  setHostSession(createHostSession(config, tokens));
  return attempt.returnTo;
};

const refreshHostSession = async (config: HostOidcConfig, refreshToken: string) => {
  try {
    const tokens = await requestTokens(config, {
      grant_type: HOST_AUTH_REFRESH_GRANT,
      refresh_token: refreshToken,
    });
    if (isSigningOut) return HOST_AUTH_REDIRECT_PENDING;
    const session = createHostSession(config, tokens, refreshToken);
    setHostSession(session);
    return session;
  } catch (error) {
    if (error instanceof TypeError) throw error;
    clearHostSession();
    return undefined;
  }
};

export const ensureHostSession = (config: HostOidcConfig) => {
  if (isSigningOut) return HOST_AUTH_REDIRECT_PENDING;
  const session = getHostSession();
  if (session) return Promise.resolve(session);
  const refreshToken = getHostRefreshToken();
  if (!refreshToken) return Promise.resolve(undefined);
  pendingRefresh ??= refreshHostSession(config, refreshToken).finally(() => {
    pendingRefresh = undefined;
  });
  return pendingRefresh;
};

const revokeRefreshToken = (config: HostOidcConfig, endpoint: string, token: string) =>
  fetch(endpoint, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      token,
      token_type_hint: "refresh_token",
      client_id: config.clientId,
    }),
    signal: AbortSignal.timeout(HOST_AUTH_REVOKE_TIMEOUT_MS),
  }).catch(() => undefined);

export const signOut = async (config: HostOidcConfig) => {
  isSigningOut = true;
  window.addEventListener(
    "pageshow",
    (event) => {
      if (event.persisted) window.location.reload();
    },
    { once: true },
  );
  const refreshToken = getHostRefreshToken();
  clearHostSession();
  const { end_session_endpoint, revocation_endpoint } = await discover(config).catch(() => ({
    end_session_endpoint: undefined,
    revocation_endpoint: undefined,
  }));
  if (refreshToken && revocation_endpoint) {
    await revokeRefreshToken(config, revocation_endpoint, refreshToken);
  }
  if (!end_session_endpoint) {
    window.location.assign("/");
    return;
  }
  const url = new URL(end_session_endpoint);
  url.searchParams.set("client_id", config.clientId);
  url.searchParams.set("post_logout_redirect_uri", window.location.origin);
  window.location.assign(url.href);
};
