import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";

export const GALAXY_TILE_SIZE_TO_PX_MAP: Record<AvatarSize, number> = {
  [AvatarSize.X_SMALL]: 20,
  [AvatarSize.SMALL]: 24,
  [AvatarSize.MEDIUM]: 32,
  [AvatarSize.LARGE]: 36,
  [AvatarSize.X_LARGE]: 40,
};
