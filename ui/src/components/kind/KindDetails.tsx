import type { FC, ReactNode } from "react";

import type { Kind } from "@/gen/latchkey/v1/common_pb";

import HoverDetails from "@/components/HoverDetails";
import type { useKindEntity } from "@/components/kind/hooks/useKindEntity";

interface KindDetailsProps {
  name: Kind["name"];
  entity: ReturnType<typeof useKindEntity>;
  logo: ReactNode;
}

const KindDetails: FC<KindDetailsProps> = ({ name, entity, logo }) => (
  <HoverDetails
    type={entity.isPattern ? "Kinds" : "Kind"}
    header={entity.label}
    subheader={entity.displayName ? name : undefined}
    logo={logo}
    rows={entity.domainLabel ? [{ label: "Domain", value: entity.domainLabel }] : []}
  />
);

export default KindDetails;
