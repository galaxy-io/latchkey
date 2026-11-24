import z from "zod";

const hostOidcConfigSchema = z.object({
  issuer: z.string().min(1),
  clientId: z.string().min(1),
  tenantClaim: z.string().min(1),
  subjectClaim: z.string().optional(),
  audience: z.string().optional(),
});

export const hostRuntimeConfigSchema = z.object({
  oidc: hostOidcConfigSchema.optional().catch(undefined),
});

export type HostRuntimeConfig = z.infer<typeof hostRuntimeConfigSchema>;
