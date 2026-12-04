# Security Policy

## Supported Versions

| Version | Supported |
| --- | --- |
| 0.x | Yes |

## Reporting a Vulnerability

Please report security vulnerabilities privately using
[GitHub private vulnerability reporting](https://github.com/galaxy-io/latchkey/security/advisories/new).
Do not open a public issue for a security concern.

Include a description of the vulnerability, steps to reproduce it, its
potential impact, and any suggested mitigation. Do not include credentials,
customer data, or other secrets unless they are necessary to reproduce the
issue and can be shared safely through the private report.

## Scope

We accept reports for vulnerabilities in code and release artifacts maintained
in this repository, including the server and API, the Go SDK and its
interceptor, embedded mode, the CLI, the admin UI, the Helm chart, and the
published container images.

A check that allows what it should deny, crossing from one tenant to another,
acting as another subject or as an instance-level caller such as the directory
owner, and a path that allows on an error or a timeout are in scope and are the
reports we most want.

The following are out of scope:

- Vulnerabilities solely in third-party dependencies or upstream projects,
  including the identity providers Latchkey trusts. We may update affected
  dependencies, but the underlying issue should be reported to the responsible
  upstream project.
- Issues that require an attacker to already have administrative access to the
  Latchkey deployment, its Kubernetes cluster, its PostgreSQL database, or the
  identity provider that issues its tokens.
- Actions the documentation says a tenant Admin, an operator or a domain owner
  may take.
- Reports that describe only a missing security hardening measure without a
  concrete security impact.

## Disclosure Process

When we receive a valid report, we will:

1. Triage the report and determine whether Latchkey is directly affected.
2. Develop and test a fix privately.
3. Coordinate CVE assignment through GitHub Security Advisories when warranted.
4. Publish an advisory and release a patched version.
5. Credit the reporter in the advisory unless they prefer to remain anonymous.

Please allow us a reasonable opportunity to investigate and address the issue
before public disclosure.
