import type { FC } from "react";

import type { ErrorComponentProps } from "@tanstack/react-router";

import Button from "@galaxy-io/dls/buttons/Button";
import ErrorLayout from "@galaxy-io/dls/layout/ErrorLayout";
import { ToastVariant } from "@galaxy-io/dls/toast/Toast";
import { useToast } from "@galaxy-io/dls/toast/useToast";

import { startSignIn } from "@/host/auth/oidc";
import { HOST_OIDC_CONFIG } from "@/host/utils";

import { getErrorMessage } from "@/utils/errors";

const HostSignInErrorPage: FC<ErrorComponentProps> = ({ error }) => {
  const { toast } = useToast();

  const handleSignIn = () => {
    if (!HOST_OIDC_CONFIG) return;
    startSignIn(HOST_OIDC_CONFIG, "/").catch((signInError: unknown) => {
      toast({
        header: "Sign-in failed",
        description: getErrorMessage(signInError, "The identity provider did not respond"),
        variant: ToastVariant.ERROR,
      });
    });
  };

  return (
    <ErrorLayout
      header={HOST_OIDC_CONFIG ? "Sign-in failed" : "Sign-in is not configured"}
      description={
        error instanceof Error ? error.message : "The identity provider did not sign you in"
      }
      actions={HOST_OIDC_CONFIG && <Button label="Sign in again" onClick={handleSignIn} />}
    />
  );
};

export default HostSignInErrorPage;
