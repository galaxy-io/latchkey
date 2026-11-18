import type { FC } from "react";

import { CaretDownIcon, CaretRightIcon } from "@phosphor-icons/react";

import Icon, { IconVariant } from "@galaxy-io/dls/icons/Icon";
import Flex, { AlignItems, JustifyContent } from "@galaxy-io/dls/layout/Flex";

import DomainName from "@/components/domain/DomainName";
import KindName from "@/components/kind/KindName";
import MemberLabel from "@/components/member/MemberLabel";
import RoleName from "@/components/role/RoleName";

import { ACCESS_TREE_CARET_SIZE, ACCESS_TREE_DEPTH_TO_INDENT_MAP } from "@/pages/access/constants";
import { AccessNodeType, type AccessRow } from "@/pages/access/types";

interface AccessTreeNameProps {
  row: AccessRow;
}

const AccessTreeName: FC<AccessTreeNameProps> = ({ row }) => {
  const renderLabel = () => {
    if (row.type === AccessNodeType.MEMBER) return <MemberLabel member={row.member} />;
    if (row.type === AccessNodeType.DOMAIN) return <DomainName domain={row.domain} />;
    if (row.type === AccessNodeType.KIND) return <KindName name={row.kind?.name ?? ""} />;
    if (row.type === AccessNodeType.ROLE) return <RoleName name={row.role?.name ?? ""} />;
    return <MemberLabel member={row.binding?.member} />;
  };

  return (
    <Flex
      alignItems={AlignItems.CENTER}
      gap={8}
      padding={[0, 0, 0, ACCESS_TREE_DEPTH_TO_INDENT_MAP[row.depth] ?? 0]}
      minWidth={0}
    >
      <Flex
        alignItems={AlignItems.CENTER}
        justifyContent={JustifyContent.CENTER}
        width={ACCESS_TREE_CARET_SIZE}
        shrink={0}
      >
        {row.childCount > 0 && (
          <Icon
            component={row.isExpanded ? CaretDownIcon : CaretRightIcon}
            size={ACCESS_TREE_CARET_SIZE}
            variant={IconVariant.TERTIARY}
          />
        )}
      </Flex>
      {renderLabel()}
    </Flex>
  );
};

export default AccessTreeName;
