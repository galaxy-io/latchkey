import { isSearchMatch } from "@galaxy-io/dls/utils/search";

import type { Kind } from "@/gen/latchkey/v1/common_pb";

import { readKindDomain } from "@/components/domain/utils";
import { formatKindLabel } from "@/components/kind/utils";

export const filterKinds = (kinds: Kind[], query = "", showRetired = false, domain?: string) =>
  kinds.filter(
    (kind) =>
      (showRetired || !kind.retired) &&
      (!domain || readKindDomain(kind.name) === domain) &&
      isSearchMatch(query, kind.name, formatKindLabel(kind)),
  );

export const formatKindScope = (kind: Kind) => {
  if (kind.parentKind) return `Through ${kind.parentKind}`;
  return kind.resourceScoped ? "Tenant or one resource" : "Tenant";
};
