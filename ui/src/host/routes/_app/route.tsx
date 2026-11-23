import { createFileRoute } from "@tanstack/react-router";

import {
  HOST_AUTH_NOT_CONFIGURED_MESSAGE,
  HOST_AUTH_REDIRECT_PENDING,
} from "@/host/auth/constants";
import { startSignIn } from "@/host/auth/oidc";
import { getHostSession } from "@/host/auth/session";
import AppLayout from "@/host/layouts/app/AppLayout";
import HostSignInErrorPage from "@/host/pages/HostSignInErrorPage";
import { HOST_OIDC_CONFIG } from "@/host/utils";

export const Route = createFileRoute("/_app")({
  beforeLoad: async ({ location }) => {
    if (!HOST_OIDC_CONFIG) throw new Error(HOST_AUTH_NOT_CONFIGURED_MESSAGE);
    const session = getHostSession();
    if (session) return { tenant: session.tenant };
    await startSignIn(HOST_OIDC_CONFIG, location.href);
    return HOST_AUTH_REDIRECT_PENDING;
  },
  component: AppLayout,
  errorComponent: HostSignInErrorPage,
});
