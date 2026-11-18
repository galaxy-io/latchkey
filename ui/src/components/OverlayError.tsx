import type { FC } from "react";

import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import ErrorLayout from "@galaxy-io/dls/layout/ErrorLayout";

import { IS_DEBUG } from "@/constants";

interface OverlayErrorProps {
  header: string;
  description: string;
  error?: Error | null;
  onClose: () => void;
}

const OverlayError: FC<OverlayErrorProps> = ({ header, description, error, onClose }) => (
  <ErrorLayout
    header={header}
    description={description}
    detail={IS_DEBUG ? error?.message : undefined}
    actions={<Button label="Close" variant={ButtonVariant.SECONDARY} onClick={onClose} />}
  />
);

export default OverlayError;
