import type { FC, ReactNode } from "react";

import PoweredBy, { PoweredByWordmark } from "@galaxy-io/dls/brand/PoweredBy";
import { AppFrameToggle } from "@galaxy-io/dls/layout/AppFrame";
import Flex, { AlignItems, JustifyContent } from "@galaxy-io/dls/layout/Flex";
import SidebarNav, { NavItem } from "@galaxy-io/dls/navigation/SidebarNav";
import { t } from "@galaxy-io/dls/theme/tokens/t";

import RouterLink from "@/components/RouterLink";

import { useLatchkeyMatchRoute } from "@/module/hooks";
import {
  LATCHKEY_NAV_ITEM_TO_ICON_MAP,
  LATCHKEY_NAV_ITEM_TO_LABEL_MAP,
  LATCHKEY_NAV_ITEM_TO_PATH_MAP,
  LATCHKEY_NAV_ITEMS,
} from "@/module/nav";
import { createLatchkeyHref } from "@/module/paths";

import { DOCUMENTATION_URL } from "@/constants";

interface MainLayoutSidebarProps {
  footer?: ReactNode;
}

const MainLayoutSidebar: FC<MainLayoutSidebarProps> = ({ footer }) => {
  const matchRoute = useLatchkeyMatchRoute();

  const activeItem = LATCHKEY_NAV_ITEMS.find((item) =>
    matchRoute(LATCHKEY_NAV_ITEM_TO_PATH_MAP[item], { fuzzy: true }),
  );

  return (
    <SidebarNav
      ariaLabel="Latchkey"
      hasDividers={false}
      footer={
        <>
          {footer}
          <Flex
            alignItems={AlignItems.CENTER}
            justifyContent={JustifyContent.SPACE_BETWEEN}
            height={t.size.control.xLarge}
          >
            <PoweredBy
              wordmark={PoweredByWordmark.LATCHKEY}
              href={DOCUMENTATION_URL}
              ariaLabel="Latchkey documentation"
            />
            <AppFrameToggle />
          </Flex>
        </>
      }
    >
      {LATCHKEY_NAV_ITEMS.map((item) => (
        <NavItem
          key={item}
          label={LATCHKEY_NAV_ITEM_TO_LABEL_MAP[item]}
          icon={LATCHKEY_NAV_ITEM_TO_ICON_MAP[item]}
          href={createLatchkeyHref(LATCHKEY_NAV_ITEM_TO_PATH_MAP[item])}
          as={RouterLink}
          isActive={activeItem === item}
        />
      ))}
    </SidebarNav>
  );
};

export default MainLayoutSidebar;
