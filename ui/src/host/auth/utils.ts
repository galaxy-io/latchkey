const encodeBase64Url = (bytes: Uint8Array) =>
  btoa(String.fromCharCode(...bytes))
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/, "");

export const createRandomString = (byteLength = 32) =>
  encodeBase64Url(crypto.getRandomValues(new Uint8Array(byteLength)));

export const createCodeChallenge = async (verifier: string) =>
  encodeBase64Url(
    new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier))),
  );

export const decodeJwtClaims = (token: string): Record<string, unknown> => {
  const payload = token.split(".")[1];
  if (!payload) return {};
  try {
    const binary = atob(payload.replace(/-/g, "+").replace(/_/g, "/"));
    const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0));
    return JSON.parse(new TextDecoder().decode(bytes)) as Record<string, unknown>;
  } catch {
    return {};
  }
};

export const readStringClaim = (claims: Record<string, unknown>, name: string) => {
  const value = claims[name];
  return typeof value === "string" ? value : undefined;
};

export const getReturnToPath = (returnTo: string | null | undefined) =>
  returnTo?.startsWith("/") && !returnTo.startsWith("//") ? returnTo : "/";
