import type { FC } from "react";

import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";
import { FontFamily } from "@galaxy-io/dls/theme/enums";
import Tooltip from "@galaxy-io/dls/tooltip/Tooltip";

import type { Kind } from "@/gen/latchkey/v1/common_pb";

import DomainLogo from "@/components/domain/DomainLogo";
import { useKindEntity } from "@/components/kind/hooks/useKindEntity";
import KindDetails from "@/components/kind/KindDetails";

interface KindNameProps {
  name: Kind["name"];
  isRetired?: boolean;
}

const KindName: FC<KindNameProps> = ({ name, isRetired = false }) => {
  const entity = useKindEntity(name);
  const logo = entity.domainLabel && (
    <DomainLogo label={entity.domainLabel} domain={entity.domain} />
  );

  return (
    <Flex alignItems={AlignItems.CENTER} gap={8} minWidth={0}>
      {logo}
      <Tooltip body={<KindDetails name={name} entity={entity} logo={logo} />}>
        <Text
          size={TextSize.BODY_SM}
          variant={isRetired ? TextVariant.TERTIARY : TextVariant.PRIMARY}
          family={entity.displayName ? FontFamily.SANS : FontFamily.MONO}
          lineClamp={1}
          hasTooltip
        >
          {entity.label}
        </Text>
      </Tooltip>
    </Flex>
  );
};

export default KindName;
