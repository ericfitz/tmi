# ADR: Move to oapi-codegen v2.9.0, keep the wire format, use one machine-wide binary

- Status: accepted (human decision, Eric, 2026-12-06)
- Context: agentmesh needs OpenAPI 3.1 support (oapi-codegen v2.8+). Eric's direction: if every repo agrees on one version, upgrade the machine-wide `~/go/bin/oapi-codegen` and drop repo-specific installs (supersedes the earlier "pin per repo via `go get -tool`" guidance). tmi-clients doesn't use oapi-codegen; agentmesh accepts v2.9.0. For tmi, v2.9.0 drops `omitempty` from ~165 nullable optional fields, which would serialize unset fields as `null`.
- Options: (A) tmi stays on v2.7.1 and agentmesh pins v2.9.0 locally; (B) tmi moves to v2.9.0 and adds `x-omitempty: true` to keep the wire format; (C) tmi moves and accepts `null` on the wire.
- Decision: B. Annotate every nullable, non-required property with `x-omitempty: true` (generated `json:` tags are identical to v2.7.1). Pin CI (`.github/workflows/version.yml`) to v2.9.0 in the same PR. Upgrade the machine-wide binary to v2.9.0 only after that PR is on main.
- Consequences: new nullable optional properties must carry `x-omitempty: true` (enforcement tracked in #1331). String path params are no longer double-decoded (a `%` in a decoded value reaches the handler instead of a binder 400).
