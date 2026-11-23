import type { FC } from "react";

import type { ErrorComponentProps } from "@tanstack/react-router";

import Button from "@galaxy-io/dls/buttons/Button";
import ErrorLayout from "@galaxy-io/dls/layout/ErrorLayout";

import { startSignIn } from "@/host/auth/oidc";
import { HOST_OIDC_CONFIG } from "@/host/utils";

const HostSignInErrorPage: FC<ErrorComponentProps> = ({ error }) => (
  <ErrorLayout
    header={HOST_OIDC_CONFIG ? "Sign-in failed" : "Sign-in is not configured"}
    description={
      error instanceof Error ? error.message : "The identity provider did not sign you in"
    }
    actions={
      HOST_OIDC_CONFIG && (
        <Button
          label="Sign in again"
          onClick={() => {
            if (HOST_OIDC_CONFIG) void startSignIn(HOST_OIDC_CONFIG, "/");
          }}
        />
      )
    }
  />
);

export default HostSignInErrorPage;
