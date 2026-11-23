import type { Kind } from "@/gen/latchkey/v1/common_pb";

import { createIndexer } from "@/utils/lookups";

export const formatKindLabel = ({ name, displayName }: Pick<Kind, "name" | "displayName">) =>
  displayName || name;

export const indexKindsByName = createIndexer((kind: Kind) => kind.name);
