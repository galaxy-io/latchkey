import { type FC, useMemo } from "react";

import { MagnifyingGlassIcon } from "@phosphor-icons/react";

import Alert, { AlertVariant } from "@galaxy-io/dls/feedback/Alert";
import SelectInput from "@galaxy-io/dls/inputs/SelectInput";
import SwitchInput from "@galaxy-io/dls/inputs/SwitchInput";
import Box from "@galaxy-io/dls/layout/Box";
import EmptyLayout from "@galaxy-io/dls/layout/EmptyLayout";
import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import PageLayout from "@galaxy-io/dls/layout/PageLayout";

import { createDomainOptions } from "@/components/domain/utils";
import ListSearch from "@/components/ListSearch";

import KindsTable from "@/pages/kinds/components/table/KindsTable";
import { KINDS_BANNER_HEADER, KINDS_FILTER_SELECT_WIDTH } from "@/pages/kinds/constants";
import { filterKinds } from "@/pages/kinds/utils";

import { useKindsSearch, useLatchkeySearchUpdate } from "@/module/hooks";
import type { KindsSearch } from "@/module/schemas";

import { createListDomainsInput, useSuspenseListDomainsQuery } from "@/api/queries/domains";
import { createListKindsInput, useSuspenseListKindsQuery } from "@/api/queries/kinds";

const banner = <Alert isBanner variant={AlertVariant.PRIMARY} header={KINDS_BANNER_HEADER} />;

const KindsPage: FC = () => {
  const { q, domain, retired } = useKindsSearch();
  const updateSearch = useLatchkeySearchUpdate<KindsSearch>();

  const { data } = useSuspenseListKindsQuery({ input: createListKindsInput() });
  const { data: domainsData } = useSuspenseListDomainsQuery({ input: createListDomainsInput() });
  const kinds = filterKinds(data.kinds, q, retired, domain);
  const hasRetired = data.kinds.some((kind) => kind.retired);
  const domainOptions = useMemo(
    () => createDomainOptions(data.kinds, domainsData.domains),
    [data.kinds, domainsData.domains],
  );

  const handleDomainChange = (next: string | null) => {
    void updateSearch((prev) => ({ ...prev, domain: next ?? undefined }), { replace: true });
  };

  const handleRetiredChange = (isChecked: boolean) => {
    void updateSearch((prev) => ({ ...prev, retired: isChecked || undefined }), { replace: true });
  };

  if (data.kinds.length === 0) {
    return (
      <PageLayout header="Kinds" banner={banner}>
        <EmptyLayout
          header="No kinds yet"
          description="Each domain registers its kinds through the Latchkey SDK when its service starts. Roles and bindings name them."
        />
      </PageLayout>
    );
  }

  return (
    <PageLayout
      header="Kinds"
      banner={banner}
      toolbar={
        <Flex alignItems={AlignItems.CENTER} gap={8} grow={1} minWidth={0}>
          <FlexItem grow={1} minWidth={0}>
            <ListSearch placeholder="Search kinds" />
          </FlexItem>
          <Box width={KINDS_FILTER_SELECT_WIDTH}>
            <SelectInput
              ariaLabel="Domain"
              placeholder="All domains"
              options={domainOptions}
              value={domain ?? null}
              onChange={handleDomainChange}
              isClearable
              fillWidth
            />
          </Box>
          {hasRetired && (
            <SwitchInput label="Show retired" isChecked={retired} onChange={handleRetiredChange} />
          )}
        </Flex>
      }
    >
      <KindsTable
        kinds={kinds}
        emptyState={<EmptyLayout icon={MagnifyingGlassIcon} header="No kinds match your search" />}
      />
    </PageLayout>
  );
};

export default KindsPage;
