# Security Policy

## Supported Versions

Security fixes target the latest tagged release and `main`.

| Version | Supported |
| ------- | --------- |
| Latest  | Yes       |
| Older   | No        |

## Reporting a Vulnerability

Do not open a public GitHub issue for security problems.

1. Use [GitHub private vulnerability reporting](https://github.com/eshu-hq/eshu-collector-git/security/advisories/new) or follow the [organization security policy](https://github.com/eshu-hq/.github/blob/main/SECURITY.md).
2. Include impact, reproduction steps, affected components, and any suggested mitigation.

## Security Expectations for `eshu-collector-git`

- Git credentials (`token`, `ssh_private_key`) are accepted only via stdin
  `Request.Config` and never passed on argv, written to `.git/config`, or logged.
- Userinfo credentials embedded in `remote_url` are rejected; bearer/PAT tokens
  require `https://`.
- Never commit credentials, tokens, or private keys to the repository or tests.
