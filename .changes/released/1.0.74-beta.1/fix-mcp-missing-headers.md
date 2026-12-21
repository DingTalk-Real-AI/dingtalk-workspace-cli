---
category: Fixed
---

- **MCP request headers** — preserves `x-dingtalk-ext` and `x-dws-agent-*` on trusted official DingTalk MCP gateway requests for published MCP paths (`dws mcp published`, `dws ec`, `dws aicard template`), and attaches `x-dingtalk-ext` to trusted-gateway `mcp-meta` discovery requests while keeping Agent metadata, delegator headers, plugins, and untrusted custom endpoints isolated.
