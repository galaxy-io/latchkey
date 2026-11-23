import type { FC } from "react";

import { FontFamily } from "@galaxy-io/dls/theme/enums";

import type { Kind } from "@/gen/latchkey/v1/common_pb";

import DomainLogo from "@/components/domain/DomainLogo";
import KindDetails from "@/components/kind/KindDetails";
import Mention from "@/components/Mention";

import { useKindEntity } from "@/hooks/useKindEntity";

interface KindMentionProps {
  name: Kind["name"];
}

const KindMention: FC<KindMentionProps> = ({ name }) => {
  const entity = useKindEntity(name);

  return (
    <Mention
      label={entity.label}
      family={entity.displayName ? FontFamily.SANS : FontFamily.MONO}
      details={
        <KindDetails
          name={name}
          entity={entity}
          logo={
            entity.domainLabel && <DomainLogo label={entity.domainLabel} domain={entity.domain} />
          }
        />
      }
    />
  );
};

export default KindMention;
