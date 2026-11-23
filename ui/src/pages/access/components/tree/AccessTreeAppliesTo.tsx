import type { FC } from "react";

import pluralize from "pluralize";

import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";

import BindingScope from "@/components/binding/BindingScope";

import type { AccessRow } from "@/pages/access/types";

interface AccessTreeAppliesToProps {
  row: AccessRow;
}

const AccessTreeAppliesTo: FC<AccessTreeAppliesToProps> = ({ row }) => {
  if (row.binding) return <BindingScope scope={row.binding.scope} />;

  return (
    <Text
      size={TextSize.BODY_SM}
      variant={row.appliesCount > 0 ? TextVariant.SECONDARY : TextVariant.TERTIARY}
      lineClamp={1}
    >
      {row.appliesCount > 0
        ? pluralize(row.appliesNoun, row.appliesCount, true)
        : `No ${pluralize(row.appliesNoun)}`}
    </Text>
  );
};

export default AccessTreeAppliesTo;
