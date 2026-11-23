import type { FC } from "react";

import GalaxyLatchkeyWordmark from "@galaxy-io/dls/brand/GalaxyLatchkeyWordmark";
import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";

const LATCHKEY_SOURCE_WORDMARK_HEIGHT = 12;

const LatchkeySource: FC = () => (
  <Flex alignItems={AlignItems.CENTER} shrink={0}>
    <GalaxyLatchkeyWordmark size={LATCHKEY_SOURCE_WORDMARK_HEIGHT} ariaLabel="Latchkey" />
  </Flex>
);

export default LatchkeySource;
