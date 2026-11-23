import type { Domain, Kind } from "@/gen/latchkey/v1/common_pb";

import {
  DOMAIN_RESTRICTED,
  DOMAIN_WILDCARD_SUFFIX,
  KIND_NAME_SEPARATOR,
} from "@/components/domain/constants";
import { formatKindLabel } from "@/components/kind/utils";

import { createIndexer } from "@/utils/lookups";

type DomainList = readonly Domain[];

export const readKindDomain = (kindName: Kind["name"]) =>
  kindName.split(KIND_NAME_SEPARATOR)[0] ?? kindName;

export const readKindPatternDomain = (name: Kind["name"]) =>
  name.includes(KIND_NAME_SEPARATOR) ? readKindDomain(name) : undefined;

const indexDomainsByName = createIndexer((domain: Domain) => domain.name);

export const findDomain = (domain: string, domains: DomainList) =>
  indexDomainsByName(domains).get(domain);

export const formatDomainLabel = (domain: string, domains: DomainList) =>
  findDomain(domain, domains)?.displayName || domain;

export const matchesKindPattern = (pattern: string, kindName: Kind["name"]) =>
  pattern.endsWith(DOMAIN_WILDCARD_SUFFIX)
    ? kindName.startsWith(pattern.slice(0, -1))
    : pattern === kindName;

export const groupKindsByDomain = (kinds: Kind[]) => {
  const byDomain = new Map<string, Kind[]>();
  for (const kind of [...kinds].sort((a, b) => a.name.localeCompare(b.name))) {
    const domain = readKindDomain(kind.name);
    byDomain.set(domain, [...(byDomain.get(domain) ?? []), kind]);
  }
  return [...byDomain.entries()].sort(([a], [b]) => a.localeCompare(b));
};

export const createKindOptions = (kinds: Kind[], domains: DomainList) =>
  groupKindsByDomain(kinds).flatMap(([domain, domainKinds]) =>
    domainKinds.map((kind) => ({
      id: kind.name,
      label: formatKindLabel(kind),
      description: kind.displayName ? kind.name : undefined,
      group: formatDomainLabel(domain, domains),
    })),
  );

export const createDomainOptions = (kinds: Kind[], domains: DomainList) =>
  groupKindsByDomain(kinds).map(([domain]) => ({
    id: domain,
    label: formatDomainLabel(domain, domains),
  }));

export const isRestrictedKind = (kind: Kind) =>
  kind.adminOnly || readKindDomain(kind.name) === DOMAIN_RESTRICTED;
