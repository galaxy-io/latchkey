import { createFileRoute, redirect } from "@tanstack/react-router";

import { completeSignIn } from "@/host/auth/oidc";
import HostSignInErrorPage from "@/host/pages/HostSignInErrorPage";
import { HOST_OIDC_CONFIG } from "@/host/utils";

export const Route = createFileRoute("/auth/callback")({
  beforeLoad: async ({ location }) => {
    if (!HOST_OIDC_CONFIG) throw redirect({ to: "/" });
    const returnTo = await completeSignIn(
      HOST_OIDC_CONFIG,
      new URLSearchParams(location.searchStr),
    );
    throw redirect({ href: returnTo, replace: true });
  },
  errorComponent: HostSignInErrorPage,
});
