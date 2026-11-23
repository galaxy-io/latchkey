export interface HostOidcConfig {
  issuer: string;
  clientId: string;
  tenantClaim: string;
  subjectClaim: string;
  /** The API's audience, requested for the access token when set. */
  audience?: string;
}

export interface HostSession {
  accessToken: string;
  expiresAt: number;
  tenant: string;
  subjectId: string;
  name?: string;
  email?: string;
}

export interface HostSignInAttempt {
  state: string;
  verifier: string;
  returnTo: string;
}
