import type { FC } from "react";

import Button from "@galaxy-io/dls/buttons/Button";
import ErrorLayout from "@galaxy-io/dls/layout/ErrorLayout";

import RouterLink from "@/components/RouterLink";

import { createLatchkeyHref, LatchkeyPath } from "@/module/paths";

const NotFoundPage: FC = () => (
  <ErrorLayout
    header="Page not found"
    description="The page you are looking for does not exist."
    actions={
      <Button label="Go to access" href={createLatchkeyHref(LatchkeyPath.ACCESS)} as={RouterLink} />
    }
  />
);

export default NotFoundPage;
