import type { FC } from "react";

import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import Text, { TextSize, TextWeight } from "@galaxy-io/dls/text/Text";
import { FontFamily } from "@galaxy-io/dls/theme/enums";

import DomainLogo from "@/components/domain/DomainLogo";
import { findDomain, formatDomainLabel } from "@/components/domain/utils";

import { createListDomainsInput, useListDomainsQuery } from "@/api/queries/domains";

interface DomainNameProps {
  domain: string;
}

const DomainName: FC<DomainNameProps> = ({ domain }) => {
  const { data } = useListDomainsQuery({ input: createListDomainsInput() });
  const domains = data?.domains ?? [];
  const record = findDomain(domain, domains);
  const label = formatDomainLabel(domain, domains);

  return (
    <Flex alignItems={AlignItems.CENTER} gap={8} minWidth={0}>
      <DomainLogo label={label} domain={record} />
      <Text
        size={TextSize.BODY_SM}
        weight={TextWeight.MEDIUM}
        family={record?.displayName ? FontFamily.SANS : FontFamily.MONO}
        lineClamp={1}
      >
        {label}
      </Text>
    </Flex>
  );
};

export default DomainName;
