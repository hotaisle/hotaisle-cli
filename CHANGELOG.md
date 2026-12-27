# Changelog

## Unreleased

### Added

- Add SSH login (`hotaisle login --ssh`) with `ssh-agent` (`SSH_AUTH_SOCK`) support, key-type filtering via `hotaisle.SupportedSSHKey`, `--ssh-identity` / `-i` (private key or `.pub` matching an agent key), `--ssh-agent-only`, passphrase prompting for encrypted files not in the agent, saved fingerprint prioritization, and optional `--create-api-key` / `--key-label` minting.
- Add email-link login (`hotaisle login --email ADDRESS`) with visual request-code (`XXXX-XXXX`) verification, bounded approval waiting (`--timeout`), automatic CLI API key minting with owner and active team roles, and clean session logout.
- Add interactive authentication method selection to `hotaisle login` / `setup`, `HOTAISLE_AUTH_METHOD` environment override, and `hotaisle logout` to clear saved local credentials.

### Breaking changes: Hot Aisle Go SDK

- Rebuilt the CLI on top of `github.com/hotaisle/hotaisle-go` (`v0.1.1`) and removed the legacy generated `client/` package, `internal/api/` wrapper, and local `swagger.json` copy.
- `cmd/cli.Execute` and `cmd/cli.NewCommand` now accept `...hotaisle.Option` instead of `...client.Option`.
- Missing or blank API tokens now fail locally with exit code 3 (`authentication`) before sending HTTP requests; API-key sessions authenticate via `hotaisle.Client.AuthenticateAPIKey`.
- `team purchase-credits` now returns Stripe Checkout details directly via the SDK; the legacy HTTP 202 `approval_requested` response branch has been removed to match HotManager.
- Collection endpoints now require valid JSON (`[]` or `null`) per the SDK wire contract instead of accepting empty `200`/`204` bodies.
- API models now come directly from `github.com/hotaisle/hotaisle-go/api`, adding fields such as `status` and `deployment_id` on VMs, `deployment_id` on bare metal servers, `email_auth_enabled` on users, `created`/`updated` on API keys, and fractional `hourly_rate` values on team balances.
- `team update` and `api-keys update` now transmit only flags explicitly set on the command line, preserving unset server values and allowing `--description ""` or `--label ""` to clear fields.
- Migration: Go callers importing `github.com/hotaisle/hotaisle-cli/client` must migrate to `github.com/hotaisle/hotaisle-go` and `github.com/hotaisle/hotaisle-go/api`. Callers embedding `cmd/cli.Execute` or `cmd/cli.NewCommand` must pass `hotaisle.Option` values (for example `hotaisle.WithHTTPClient`).

### Breaking changes: Authorization header

- Resource requests now send `Authorization: Bearer <key>` instead of forwarding the configured value verbatim. Legacy raw keys and typed `ha_ak_` keys are supported; existing case-insensitive `Token` and `Bearer` prefixes are normalized without duplication. Empty credentials still send no Authorization header.
- Migration: keep existing saved credentials, environment variables, and `--token-stdin` inputs unchanged; no key rotation is needed. Update proxies, integrations, or request fixtures that relied on bare Authorization values or the legacy `Token` scheme to expect `Bearer`.
- API-key creation still exposes the full typed credential only at issuance. Listed metadata and management paths retain the raw lookup prefix, separate from the `ha_ak_` credential marker.

### Fixed

- Download the pinned APT repository tooling from Debian's official archive after the previous GitLab package site disappeared. Verify the archive checksum, use compatible Ubuntu 26.04 runners, and test package version retention in CI. Install this tooling before publishing a release so download or installation failures are caught before the tag and artifacts are published.

### Release tooling

- Replace the Node/npm release toolchain with a Go release planner and `gh` publishing in GitHub Actions. Publishing remains in CI, using the existing GitHub App token, package repository updates, and artifact attestation.
- Preserve major releases for breaking headers and migration footers (including before 1.0), minor releases for features, and a patch release for other nonempty change sets. Keep prominent migration notes and links to commits and issues.
- Remove semantic-release, Biome, Ultracite, their npm dependency tree and lockfile, Node setup steps, and npm Dependabot configuration. Validate workflows with pinned actionlint and test release policy with Go.

### Dependencies

- Upgrade `github.com/urfave/cli/v3` to v3.17.1 for flag parsing and shell completion fixes. Refresh SSH and HTTP signing dependencies, including `golang.org/x/crypto` v0.62.0.
- Require Go 1.27.5 or later, upgrade `github.com/urfave/cli/v3` to v3.15.2, and refresh `golang.org/x/term`, `golang.org/x/sys`, pinned Go development tools, and CodeQL GitHub Actions (`v4.39.7`).
- Require Go 1.27.4 or later, including the `net/http` security fix for GO-2026-6859.
- Refresh terminal/system dependencies, pinned development tools, and GitHub Actions to their current stable releases. Include the CodeQL updates proposed by Dependabot.
- Upgrade the YAML test dependency (`go.yaml.in/yaml/v3`) from 3.0.5 to 3.0.6.

## 1.0.0

### Breaking changes: CLI output defaults

Command results now default to human-readable text, including when piped or redirected. This changes the JSON defaults in the 0.10.x releases. Scripts must explicitly request `--json` after upgrading.

| Behavior | Previous default | New default |
| --- | --- | --- |
| Identity, account keys, teams, instances, availability, and data returned by mutations | JSON | Labeled text, aligned tables, and nested details |
| Empty resource, availability, team, member, invitation, and key lists | `null` or an empty JSON array | An explanatory message |
| Unset configuration values | Empty output | An explanatory message |
| Saving configuration | Silent or logged acknowledgement | A confirmation on stdout |

JSON output remains available with `--json`, preserving field names, types, and units. Empty JSON lists are consistently `[]`. Human output formats prices as USD and capacities as GiB; JSON retains cents and bytes. Valid zero values remain visible, and missing price quotes remain `null` in JSON.

Missing or malformed resource objects now fail with an `invalid_response` error instead of appearing as successful objects filled with default values. Errors go to stderr; usage errors no longer print help to stdout. Payment approval requests are reported explicitly and do not imply that credits have been added.

### Migration

Add `--json` before the command wherever a script parses the result:

```sh
# Previous releases
hotaisle user get | jq -r '.user.email'

# After upgrading
hotaisle --json user get | jq -r '.user.email'
# The new alias supports the same JSON result.
hotaisle --json whoami | jq -r '.user.email'
```

Use `--agent` for Markdown results and errors intended for agents. JSON and agent modes never prompt and use the documented [categorized exit codes](README.md#automation-output); default text mode retains exit code 1 for errors.

Help and version remain plain text. `quickstart` (alias `skill`) intentionally returns an installable Markdown document; `--json quickstart` wraps it with version metadata.

### Rental table output

The default `rentals` / `offers` output is now a compact terminal table with dynamically padded columns, right-aligned numbers, shorter headings, and plain text. GPU requirements, quantities, prices, and minimum reservation times retain their meaning.

Use `--agent` to retain Markdown tables or `--json` for structured rental options.

Empty rental searches show the team and the message "No rental options are currently available for this team. Please try again later." without pricing or bundle notes. Those notes appear only when rental options are returned, in both terminal and agent output.

### Added

- Direct account commands: `login`, `whoami`, `ssh-keys`, and `api-keys`, while preserving the existing nested commands.
- SSH key registration from files, inline input, or stdin, with account-key reuse and optional checks for running instances.
- Direct SSH commands and `ssh://` addresses for VMs and bare metal servers.
- Rental discovery with GPU bundle requirements, availability, prices, and minimum reservations.
- Markdown agent output and an embedded skill matching the installed CLI version and commit.

### Dependencies

- Update Biome to 2.6.4 and Ultracite to 8.1.0, and refresh compatible transitive npm dependencies in the lockfile. Apply the updated tools' required Unicode-aware named regex captures and YAML formatting without changing release classification or package contents.
- Update the CI and release Node.js runtime to 26.13.0 and CodeQL to 4.39.1, retaining full commit pins for GitHub Actions. Other action pins, Go dependencies, Go build tools, Just, and the pinned APT repository tooling were verified against their current stable releases.

### Release automation

Changes to existing defaults are marked with both a breaking commit header (`type(scope)!: subject`) and a `BREAKING CHANGE:` migration footer. Release analysis and release notes now recognize `!` headers on their own as well as singular and plural breaking-change footers.

Breaking changes select a major release, including before 1.0. Under the current versioning policy, a major bump from `v0.10.8` produces `v1.0.0`. These migration notes remain prominent in the generated release notes. CI and release builds now check commit classification and breaking-change notes before publishing.
