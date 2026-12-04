export interface HostOidcConfig {
  issuer: string;
  clientId: string;
  tenantClaim: string;
  subjectClaim: string;
  audience?: string;
}

export interface HostSession {
  accessToken: string;
  expiresAt: number;
  tenant: string;
  subjectId: string;
  name?: string;
  email?: string;
  refreshToken?: string;
}

export interface HostSignInAttempt {
  state: string;
  verifier: string;
  returnTo: string;
  offline: boolean;
}
