import { type FC, useMemo } from "react";

import { MoonIcon, SignOutIcon, SunIcon } from "@phosphor-icons/react";
import { useRouteContext } from "@tanstack/react-router";

import { useDisclosure } from "@galaxy-io/dls/hooks/useDisclosure";
import CommandPalette, { type CommandPaletteItem } from "@galaxy-io/dls/navigation/CommandPalette";
import { GalaxyTheme } from "@galaxy-io/dls/theme/enums";
import { useGalaxyTheme } from "@galaxy-io/dls/theme/useGalaxyTheme";

import { useLatchkeyCommandItems } from "@/module/commands";

import { signOut } from "@/host/auth/oidc";
import {
  APP_LAYOUT_COMMAND_PALETTE_GROUP_ACCOUNT,
  APP_LAYOUT_COMMAND_PALETTE_GROUP_PREFERENCES,
  APP_LAYOUT_COMMAND_PALETTE_PLACEHOLDER,
  APP_LAYOUT_COMMAND_PALETTE_STORAGE_KEY,
} from "@/host/layouts/app/constants";
import { HOST_OIDC_CONFIG } from "@/host/utils";

const oidc = HOST_OIDC_CONFIG;

const APP_LAYOUT_ACCOUNT_ITEMS: CommandPaletteItem[] = oidc
  ? [
      {
        id: "sign-out",
        label: "Sign out",
        icon: SignOutIcon,
        group: APP_LAYOUT_COMMAND_PALETTE_GROUP_ACCOUNT,
        keywords: ["log out", "logout", "sign out"],
        onSelect: () => void signOut(oidc),
      },
    ]
  : [];

const AppLayoutCommandPalette: FC = () => {
  const palette = useDisclosure();
  const { activeTheme, setTheme } = useGalaxyTheme();
  const { tenant } = useRouteContext({ from: "/_app" });
  const latchkeyItems = useLatchkeyCommandItems({ tenant });
  const isDark = activeTheme === GalaxyTheme.DARK;

  const items = useMemo<CommandPaletteItem[]>(
    () => [
      ...latchkeyItems,
      {
        id: "toggle-theme",
        label: isDark ? "Switch to light theme" : "Switch to dark theme",
        icon: isDark ? SunIcon : MoonIcon,
        group: APP_LAYOUT_COMMAND_PALETTE_GROUP_PREFERENCES,
        keywords: ["theme", "appearance"],
        onSelect: () => setTheme(isDark ? GalaxyTheme.LIGHT : GalaxyTheme.DARK),
      },
      ...APP_LAYOUT_ACCOUNT_ITEMS,
    ],
    [latchkeyItems, isDark, setTheme],
  );

  return (
    <CommandPalette
      items={items}
      isOpen={palette.isOpen}
      onOpenChange={palette.setIsOpen}
      shouldBindHotKey
      placeholder={APP_LAYOUT_COMMAND_PALETTE_PLACEHOLDER}
      storageKey={APP_LAYOUT_COMMAND_PALETTE_STORAGE_KEY}
    />
  );
};

export default AppLayoutCommandPalette;
