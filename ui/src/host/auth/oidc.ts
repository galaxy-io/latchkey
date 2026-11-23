import {
  HOST_AUTH_ATTEMPT_STORAGE_KEY,
  HOST_AUTH_CALLBACK_PATH,
  HOST_AUTH_SCOPES,
} from "@/host/auth/constants";
import { clearHostSession, setHostSession } from "@/host/auth/session";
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
}

interface OidcTokenResponse {
  access_token: string;
  id_token?: string;
  expires_in?: number;
}

const DEFAULT_TOKEN_LIFETIME_S = 300;

let discovery: Promise<OidcDiscovery> | undefined;
let pendingSignIn: Promise<void> | undefined;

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

const redirectToSignIn = async (config: HostOidcConfig, returnTo: string) => {
  const { authorization_endpoint } = await discover(config);
  const attempt: HostSignInAttempt = {
    state: createRandomString(),
    verifier: createRandomString(48),
    returnTo: getReturnToPath(returnTo),
  };
  sessionStorage.setItem(HOST_AUTH_ATTEMPT_STORAGE_KEY, JSON.stringify(attempt));
  const url = new URL(authorization_endpoint);
  url.search = new URLSearchParams({
    response_type: "code",
    client_id: config.clientId,
    redirect_uri: getRedirectUri(),
    scope: HOST_AUTH_SCOPES,
    state: attempt.state,
    code_challenge: await createCodeChallenge(attempt.verifier),
    code_challenge_method: "S256",
    ...(config.audience ? { audience: config.audience } : {}),
  }).toString();
  window.location.assign(url.href);
};

export const startSignIn = (config: HostOidcConfig, returnTo: string) => {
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

export const completeSignIn = async (config: HostOidcConfig, search: URLSearchParams) => {
  const attempt = takeSignInAttempt();
  const error = search.get("error");
  if (error) throw new Error(search.get("error_description") ?? error);
  const code = search.get("code");
  if (!attempt || !code || search.get("state") !== attempt.state) {
    throw new Error("This sign-in link is stale or was not started here. Sign in again.");
  }
  const { token_endpoint } = await discover(config);
  const response = await fetch(token_endpoint, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      grant_type: "authorization_code",
      code,
      redirect_uri: getRedirectUri(),
      client_id: config.clientId,
      code_verifier: attempt.verifier,
    }),
  });
  if (!response.ok)
    throw new Error(`The identity provider refused the sign-in: ${response.status}`);
  const tokens = (await response.json()) as OidcTokenResponse;
  const claims = decodeJwtClaims(tokens.access_token);
  const profile = tokens.id_token ? decodeJwtClaims(tokens.id_token) : claims;
  const tenant = readStringClaim(claims, config.tenantClaim);
  const subjectId = readStringClaim(claims, config.subjectClaim);
  if (!tenant || !subjectId) {
    throw new Error(`The token names no tenant in its ${config.tenantClaim} claim, or no subject.`);
  }
  const session: HostSession = {
    accessToken: tokens.access_token,
    expiresAt: Date.now() + (tokens.expires_in ?? DEFAULT_TOKEN_LIFETIME_S) * 1000,
    tenant,
    subjectId,
    name: readStringClaim(profile, "name") ?? readStringClaim(profile, "preferred_username"),
    email: readStringClaim(profile, "email"),
  };
  setHostSession(session);
  return attempt.returnTo;
};

export const signOut = async (config: HostOidcConfig) => {
  clearHostSession();
  const { end_session_endpoint } = await discover(config).catch(() => ({
    end_session_endpoint: undefined,
  }));
  if (!end_session_endpoint) {
    window.location.assign("/");
    return;
  }
  const url = new URL(end_session_endpoint);
  url.searchParams.set("client_id", config.clientId);
  url.searchParams.set("post_logout_redirect_uri", window.location.origin);
  window.location.assign(url.href);
};
