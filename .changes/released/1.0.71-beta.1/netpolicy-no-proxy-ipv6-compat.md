---
category: Fixed
---

- **Network `NO_PROXY` IPv6 and environment compatibility** — accepts bracketed IPv6 literals (such as `[::1]`) and bracketed IPv6 CIDRs in bypass rules, normalizes trailing dots on hostnames, includes the configuration source in validation errors, and skips unrecognized non-standard entries from ambient `NO_PROXY`/`no_proxy` environment variables while keeping `--no-proxy`, `DWS_NO_PROXY`, and saved profiles strictly validated.
