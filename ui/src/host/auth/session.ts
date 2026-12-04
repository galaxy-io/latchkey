import { HOST_AUTH_EXPIRY_SKEW_MS } from "@/host/auth/constants";
import type { HostSession } from "@/host/auth/types";

let currentSession: HostSession | undefined;

export const getHostSession = (): HostSession | undefined =>
  currentSession && currentSession.expiresAt - HOST_AUTH_EXPIRY_SKEW_MS > Date.now()
    ? currentSession
    : undefined;

export const getHostRefreshToken = () => currentSession?.refreshToken;

export const setHostSession = (session: HostSession) => {
  currentSession = session;
};

export const clearHostSession = () => {
  currentSession = undefined;
};
