import z from "zod";

import { AuditEntity } from "@/components/audit/types";

import { AccessShapeFilter, AccessView } from "@/pages/access/types";
import { AuditTimeframe } from "@/pages/audit/types";
import { BindingsScopeFilter } from "@/pages/bindings/types";

import { Flow } from "@/module/types";

export const listSearchParamsSchema = z.object({
  q: z.string().optional().catch(undefined),
});

export type ListSearchParams = z.infer<typeof listSearchParamsSchema>;

export const latchkeyLayoutSearchSchema = z.object({
  flow: z.enum(Flow).optional().catch(undefined),
  role: z.string().optional().catch(undefined),
  member: z.string().optional().catch(undefined),
  group: z.string().optional().catch(undefined),
  binding: z.string().optional().catch(undefined),
});

export type LatchkeyLayoutSearch = z.infer<typeof latchkeyLayoutSearchSchema>;

export const accessSearchSchema = listSearchParamsSchema.extend({
  view: z.enum(AccessView).optional().catch(undefined),
  shape: z.enum(AccessShapeFilter).optional().catch(undefined),
  entry: z.string().optional().catch(undefined),
});

export type AccessSearch = z.infer<typeof accessSearchSchema>;

export const rolesSearchSchema = listSearchParamsSchema;

export const membersSearchSchema = listSearchParamsSchema;

export const groupsSearchSchema = listSearchParamsSchema;

export const bindingsSearchSchema = listSearchParamsSchema.extend({
  roleFilter: z.string().optional().catch(undefined),
  scopeFilter: z.enum(BindingsScopeFilter).optional().catch(undefined),
});

export type BindingsSearch = z.infer<typeof bindingsSearchSchema>;

export const kindsSearchSchema = listSearchParamsSchema.extend({
  domain: z.string().optional().catch(undefined),
  retired: z.boolean().optional().catch(undefined),
});

export type KindsSearch = z.infer<typeof kindsSearchSchema>;

export const auditSearchSchema = z.object({
  actor: z.string().optional().catch(undefined),
  timeframe: z.enum(AuditTimeframe).optional().catch(undefined),
  entity: z.enum(AuditEntity).optional().catch(undefined),
  entry: z.string().optional().catch(undefined),
});

export type AuditSearch = z.infer<typeof auditSearchSchema>;
