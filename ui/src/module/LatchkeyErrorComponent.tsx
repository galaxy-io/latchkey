import type { FC } from "react";

import { useQueryErrorResetBoundary } from "@tanstack/react-query";
import { type ErrorComponentProps, useRouter } from "@tanstack/react-router";

import Button from "@galaxy-io/dls/buttons/Button";
import ErrorLayout from "@galaxy-io/dls/layout/ErrorLayout";

import { IS_DEBUG } from "@/constants";

const LatchkeyErrorComponent: FC<ErrorComponentProps> = ({ error, reset }) => {
  const router = useRouter();
  const { reset: resetQueries } = useQueryErrorResetBoundary();

  const handleRetry = () => {
    resetQueries();
    reset();
    void router.invalidate();
  };

  return (
    <ErrorLayout
      header="Something went wrong"
      description="This page failed to load"
      detail={IS_DEBUG && error instanceof Error ? error.message : undefined}
      actions={<Button label="Try again" onClick={handleRetry} />}
    />
  );
};

export default LatchkeyErrorComponent;
