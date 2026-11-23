import type { FC } from "react";

import { FontFamily } from "@galaxy-io/dls/theme/enums";

import DomainLogo from "@/components/domain/DomainLogo";
import { findDomain, formatDomainLabel } from "@/components/domain/utils";
import HoverDetails from "@/components/HoverDetails";
import Mention from "@/components/Mention";

import { createListDomainsInput, useListDomainsQuery } from "@/api/queries/domains";

interface DomainMentionProps {
  domain: string;
}

const DomainMention: FC<DomainMentionProps> = ({ domain }) => {
  const { data } = useListDomainsQuery({ input: createListDomainsInput() });
  const domains = data?.domains ?? [];
  const record = findDomain(domain, domains);
  const label = formatDomainLabel(domain, domains);

  return (
    <Mention
      label={label}
      family={record?.displayName ? FontFamily.SANS : FontFamily.MONO}
      details={
        <HoverDetails
          type="Domain"
          header={label}
          subheader={record?.displayName ? domain : undefined}
          logo={<DomainLogo label={label} domain={record} />}
        />
      }
    />
  );
};

export default DomainMention;
