import type { FC } from "react";

import pluralize from "pluralize";

import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";

import ActionChips from "@/components/action/ActionChips";

import { AccessNodeType, type AccessRow } from "@/pages/access/types";

const ACCESS_NODE_TYPE_TO_CHILD_NOUN_MAP: Record<AccessNodeType, string | undefined> = {
  [AccessNodeType.MEMBER]: "domain",
  [AccessNodeType.DOMAIN]: "kind",
  [AccessNodeType.KIND]: "role",
  [AccessNodeType.ROLE]: undefined,
  [AccessNodeType.BINDING]: undefined,
};

interface AccessTreeCanProps {
  row: AccessRow;
}

const AccessTreeCan: FC<AccessTreeCanProps> = ({ row }) => {
  if (row.type === AccessNodeType.ROLE) return <ActionChips actions={row.actions} />;

  const noun = ACCESS_NODE_TYPE_TO_CHILD_NOUN_MAP[row.type];
  if (!noun) return null;

  return (
    <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY} lineClamp={1}>
      {pluralize(noun, row.childCount, true)}
    </Text>
  );
};

export default AccessTreeCan;
