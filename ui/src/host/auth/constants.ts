export const HOST_AUTH_CALLBACK_PATH = "/auth/callback";
export const HOST_AUTH_SCOPES = "openid profile email";
export const HOST_AUTH_OFFLINE_SCOPE = "offline_access";
export const HOST_AUTH_REFRESH_GRANT = "refresh_token";
export const HOST_AUTH_REVOKE_TIMEOUT_MS = 5 * 1000;
export const HOST_AUTH_ATTEMPT_STORAGE_KEY = "latchkey:sign-in";
export const HOST_AUTH_DEFAULT_SUBJECT_CLAIM = "sub";
export const HOST_AUTH_EXPIRY_SKEW_MS = 30 * 1000;
export const HOST_AUTH_NOT_CONFIGURED_MESSAGE =
  "Set LATCHKEY_UI_OIDC_CLIENT_ID on the Latchkey server to sign in to the admin UI.";

export const HOST_AUTH_REDIRECT_PENDING = new Promise<never>(() => {});
