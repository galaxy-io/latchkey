import { type FC, useState } from "react";

import { styled } from "@linaria/react";

import type { Domain } from "@/gen/latchkey/v1/common_pb";

import { DOMAIN_LOGO_HEIGHT, DOMAIN_LOGO_MAX_WIDTH } from "@/components/domain/constants";

const LogoImage = styled.img`
  display: block;
  flex-shrink: 0;
  height: ${DOMAIN_LOGO_HEIGHT}px;
  width: auto;
  max-width: ${DOMAIN_LOGO_MAX_WIDTH}px;
  object-fit: contain;
`;

interface DomainLogoProps {
  label: string;
  domain: Domain | undefined;
}

const DomainLogo: FC<DomainLogoProps> = ({ label, domain }) => {
  const [failedUrl, setFailedUrl] = useState<string>();
  const logoUrl = domain?.logoUrl;

  if (!logoUrl || logoUrl === failedUrl) return null;

  return (
    <LogoImage
      src={logoUrl}
      alt={label}
      referrerPolicy="no-referrer"
      onError={() => setFailedUrl(logoUrl)}
    />
  );
};

export default DomainLogo;
