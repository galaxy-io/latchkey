import type { FC } from "react";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import GalaxyLogomark from "@galaxy-io/dls/brand/GalaxyLogomark";
import Flex, { AlignItems, FlexVariant, JustifyContent } from "@galaxy-io/dls/layout/Flex";
import { Radius } from "@galaxy-io/dls/theme/enums";

import { GALAXY_TILE_SIZE_TO_PX_MAP } from "@/components/galaxy/constants";

interface GalaxyTileProps {
  size?: AvatarSize;
}

const GalaxyTile: FC<GalaxyTileProps> = ({ size = AvatarSize.SMALL }) => {
  const px = GALAXY_TILE_SIZE_TO_PX_MAP[size];

  return (
    <Flex
      alignItems={AlignItems.CENTER}
      justifyContent={JustifyContent.CENTER}
      variant={FlexVariant.SECONDARY}
      radius={Radius.MD}
      width={px}
      height={px}
      shrink={0}
      hasBorder
    >
      <GalaxyLogomark size={px / 2} ariaLabel="Galaxy" />
    </Flex>
  );
};

export default GalaxyTile;
