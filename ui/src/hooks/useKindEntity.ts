import type { Domain, Kind } from "@/gen/latchkey/v1/common_pb";

import { findDomain, formatDomainLabel, readKindPatternDomain } from "@/components/domain/utils";
import { formatKindLabel, indexKindsByName } from "@/components/kind/utils";

import { createListKindsInput, useListKindsQuery } from "@/api/queries/kinds";

import { useDomains } from "@/hooks/useDomains";

const NO_KINDS: Kind[] = [];

interface KindEntity {
  label: string;
  displayName: string;
  isPattern: boolean;
  domain?: Domain;
  domainLabel?: string;
}

export const useKindEntity = (name: Kind["name"]): KindEntity => {
  const domains = useDomains();
  const { data } = useListKindsQuery({ input: createListKindsInput() });
  const displayName = indexKindsByName(data?.kinds ?? NO_KINDS).get(name)?.displayName ?? "";
  const domainName = readKindPatternDomain(name);
  return {
    label: formatKindLabel({ name, displayName }),
    displayName,
    isPattern: name.includes("*"),
    domain: domainName ? findDomain(domainName, domains) : undefined,
    domainLabel: domainName ? formatDomainLabel(domainName, domains) : undefined,
  };
};
