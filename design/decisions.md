# Latchkey design decisions

Contributor material, not user docs: it lives here rather than on the docs site.
Before Latchkey goes public, reword or remove references to Galaxy-internal
proposals and Galaxy's own deployments.

These are the decisions the rest of the design follows from. When one is
challenged or changed, it gets a numbered record in this file, so the
reasoning survives the conversation that produced it. Until then, its row in
the table is the record.

| # | Decision | Why |
| --- | --- | --- |
| | Deny by default. Errors, timeouts and an unreachable service all deny. | A misconfigured product fails closed, and errors surface in metrics rather than as user reports. |
| | Everyday read comes from a default All members → Viewer binding that tenants can remove. | Read works out of the box. Before removal, the admin UI lists who would lose read. |
| | Viewer reads every kind except admin-only ones. Custom roles can never reach admin-only or `latchkey.*` kinds. | Admin only keeps meaning Admin only, even for a kind that becomes admin only later. |
| | Checks are answered from an in-memory snapshot, and Postgres is the source of truth. | Checks never touch the database. |
| | Every write that can change a decision bumps a per-tenant access revision. | Short caches still read their own writes, and a replica cut off from Postgres stops serving revoked access. |
| | Latchkey owns its own Postgres schema and roles, even when embedded. | Product code cannot read or write policy. The only crossing is `purge_resource()`. |
| | Proto annotations are the single source for both registration and enforcement. | The two cannot drift, and anything unannotated fails closed. |
| | Products push their kinds at boot, versioned and additive. | Old pods restarting during a rollout cannot flip a kind back. |
| | One explicit `LATCHKEY_MODE`. No identity provider means off. | A typo can never silently turn enforcement off. |
| | Products are claimed by configuration, not by whoever registers first. | Only the configured owner registers a product's kinds. |
| | `LATCHKEY_PRODUCTS` is the only source of product owners, and there is no ownership RPC. | Owners change when service identities change, which already happens in a deploy. One source of truth, and one less way to take over a product. |
| [0001](#0001-product-authority-covers-every-tenant-on-its-install) | A product's authority covers every tenant on its install. | Every install belongs to one organization. |
| | Latchkey is the source of truth for roles, with a one-time import of existing IdP role grants. | The Management Service stores no roles or grants, so there is one place to look. |
| | Custom roles ship in V1. | V1 scope is deliberately ambitious. |
| | Latchkey supersedes the earlier Authorization proposal and builds on its concepts. | One authorization design. |

## 0001. Product authority covers every tenant on its install

Accepted on 2026-11-06.

**Context.** One Latchkey instance can serve many tenants, and data is
partitioned by `tenant_id`. A product, however, is registered once per
instance, and its owner identity may check any subject and provision tenants
anywhere on that instance. Its authority is not partitioned by tenant. That
mismatch matters only when an instance hosts a product that serves some of
its tenants but not others. Such a product could probe the other tenants'
users and permissions through `Check`, and could create a tenant that does
not exist yet with an Admin of its choosing through `EnsureTenant`. It cannot
change access in another tenant, because management writes require that
tenant's Admin.

**Decision.** Product authority stays install-wide for V1, with the
assumption stated plainly. Every product on an instance serves all of its
tenants. Every install we expect belongs to one organization.

- Galaxy Cloud runs one instance per tenant.
- Installs Galaxy runs for a customer hold one company each, and two
  companies never share an install.
- A self-hosted SaaS that keeps its customers as tenants owns every product
  on the instance, and its backend services already reach across its
  customers.

Removing `tenant_id` is not the fix. It would drop installs with many tenants
entirely, including Filament's multi-tenant server.

**Consequences.** Onboarding a tenant needs no step to enable products for
it. An operator who wants a product limited to certain tenants must run it
against a separate instance. If shared instances with partial products
become real, add a per-product tenant list managed by operators, with all
tenants as the default so existing installs are unaffected, and revisit
`EnsureTenant` for product owners at the same time.

## Writing a record

Add a section to this page numbered in order, link it from the table, and
keep it to three short parts. **Context** says what forced a choice.
**Decision** says what was chosen. **Consequences** says what gets easier,
what gets harder, and what would make us revisit it.
