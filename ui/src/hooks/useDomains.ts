import { createListDomainsInput, useListDomainsQuery } from "@/api/queries/domains";

const NO_DOMAINS = [] as const;

export const useDomains = () => {
  const { data } = useListDomainsQuery({ input: createListDomainsInput() });
  return data?.domains ?? NO_DOMAINS;
};
