# v0.1.0 security review

*2026-11-30. Slice 8 of the [M5 plan](m5-plan.md): the final review before the `v0.1.0` tag. Code at `c19fa09` (main), fixes on branch `release/v0.1-review`.*

## How

- **Scanners:**
  - `govulncheck ./...`: no vulnerabilities.
  - `pnpm audit --prod`: none.
  - `gosec` (through golangci-lint): 21 hits, none real; see the end.
- **Three read-only reviews, each followed through the code paths end to end:**
  1. the API, sessions and the link between the API and the bot;
  2. what the bot can be made to do inside a server (moderation, Guardian, roles, welcome, tickets, lockdown);
  3. data, the dashboard and deployment.

  The earlier M5 audit covered the M0 to M4 API and dashboard. This one adds the bot side and everything since.
- **Live checks:** the medium finding about the server's ports was confirmed against the server: the firewall, and one harmless GET to the server's own address.

No critical or high findings.

## Fixed

| Finding | Severity | Fix |
|---|---|---|
| A request sent straight to the server's address (its ports are open, and the snippet trusted the header from anyone) could send any `CF-Connecting-IP`. That lets it dodge rate limits, or use up another visitor's | Medium | `deploy/hosted/host-caddy.caddy` takes the header only from Cloudflare's ranges; everyone else is counted by their own address |
| The Guardian verification role and the quarantine role skipped the dangerous-role check. Someone with Manage Server could make the verify button hand out Administrator | Medium | Checked when saved (API) and again when the button grants the role |
| A member could open and close tickets in a loop. Each closed ticket keeps its channel until staff delete it, so this could fill the server's channel limit | Medium | At most 10 tickets per member per server, open or closed, until staff delete them |
| Closing a thread ticket removed only the opener; people added with `/ticket add` could still read it | Low | Everyone but staff and Niro is removed before the thread is archived, as the channel mode already did |
| `/purge` and single-channel lockdown checked permissions server-wide only, not in the channel | Low | The moderator's permission is checked in that channel |
| Manage Threads (it reads private ticket threads), Manage Nicknames and View Audit Log could be handed out by role panels and auto-roles | Low | Added to the dangerous permissions, which the security audit also reports |
| The ban confirmation used a guessable token and kept the moderator's rank from when `/ban` ran | Low | A random 128-bit token; the moderator's Ban Members and rank are re-read when they confirm; a press by someone else keeps the buttons working |
| Unlocking a channel restored the whole saved overwrite, undoing other changes made during the lockdown | Low | Only Niro's lock bits go back |
| `/case reason` and `/case delete` ignored the module switch | Low | They respect it |
| `noPings` sent `"parse": null` | Unconfirmed | Sends empty lists, which Discord documents as "ping nobody" |
| An invalid server ID on the public invite route gave a 500 and an error log | Low | 400 |
| Containers ran with a writable filesystem and default capabilities | Low | `read_only`, `cap_drop: [ALL]` and `no-new-privileges` |
| Self-hosted dumps are unencrypted unless an age key is set, without saying so | Low | `deploy/.env.example` says it |

Each fix has a test. The Caddy snippet was validated with Caddy 2, and the image was started with the new restrictions.

## Open

| Finding | Severity | Why not now |
|---|---|---|
| A quarantined member can still pick roles from a role panel; restore gives back the saved roles without checking them again | Low | Restore returns what the member had, and Discord stops Niro from granting roles above its own. This needs a decision about what restore should do with a role that has changed since. After v0.1 |
| `/case reason` keeps no history of the old reason | Low | Deleting a case is in the audit trail; editing a reason isn't. After v0.1 |
| "Log out on all devices" ends every session but revokes only this device's Discord token | Low | The others expire with their sessions (7 days at most) and can only read identity and server list. Reading them would need access to Valkey, which is password-protected and not published |
| The bot trusts any request on the Valkey stream | Unconfirmed | Valkey is not published and needs a password in both compose files. A signature would protect a setup where someone else can reach Valkey |
| The backup container installs `age` from the network when it starts | Low | It fails closed: no `age`, no dump. A pinned image is better. After v0.1 |
| CI actions are pinned by tag, not commit | Low | The workflows have no secrets and read-only permissions |
| A role missing from the cache counts as position 0 in the moderator-versus-target check | Unconfirmed | Discord still enforces Niro's own position; the role cache is full with the guild intent |

## The server (Thiago's)

- **SSH accepts passwords.** The journal shows scanners trying them all day. The runbook says to turn password login off once key login works. It is a shared server, so this is your call, and it should be done with a second session open.
- **The server was down about 16 hours** (2026-11-28 19:36 to 2026-11-29 11:37 UTC; [runbook log](../ops/runbook.md#log)). Nothing alerted. Alertmanager needs its webhook, and an external uptime check is the only alert that works when the whole server is down.
- **Ports 80 and 443 are open to everyone.** The snippet fix makes that safe for Niro. Restricting them to Cloudflare would also cover the website, which is the website's decision.

## gosec, for the record

- Snowflake and size conversions (`G115`): IDs fit, and limits are clamped to 1 to 100 first.
- `template.CSS` on a constant (`G203`).
- `ServeFileFS` after `path.Clean` on an embedded filesystem (`G703`).
- `math/rand` and a 0644 file in the load-test harness.
- Cookies built in tests.
- A background goroutine with its own context.
