# Hosted Niro runbook

How the hosted Niro (`niro.nithron.com`) runs and what to do when something happens. The setup is [`deploy/hosted/compose.yml`](../../deploy/hosted/compose.yml) on one VPS (decision 28).

## Layout

| Service | What it does | Reachable from |
|---|---|---|
| `caddy` | HTTPS for `niro.nithron.com`, proxies to `api`. On the shared Nithron VPS, the host's own Caddy does this instead ([Shared server](#shared-server)) | the internet (80, 443) |
| `api` | Dashboard and API (`niro api`) | Caddy; `127.0.0.1:8080` on the server |
| `bot` | The Discord bot, every shard (`niro bot`). **One replica only** | not exposed |
| `migrate` | Runs database migrations, then exits. `bot` and `api` wait for it | not exposed |
| `postgres`, `valkey` | Data and caches | the compose network |
| `backup` | Nightly encrypted dump at 03:00 UTC, kept on the server | not exposed |
| `offsite` | Optional: copies the dumps off the server with restic at 04:00 ([Off-site copies](#off-site-copies)) | not exposed |
| `prometheus`, `alertmanager`, `node-exporter` | Metrics and alerts to the ops channel in the support server | the compose network |
| `grafana` | Dashboards | `127.0.0.1:3000` on the server (SSH tunnel) |

Every command below runs on the server, in the repository checkout, with:

```sh
alias dc='docker compose -f deploy/hosted/compose.yml'
```

## First setup

**What you do:**

- **The VPS:** the OVH VPS `57.129.104.41` (Ubuntu 26.04, 8 cores, 22 GB RAM), root by SSH key only (`~/.ssh/nithron_ovh`). 4 GB would do; see [baselines](baselines.md). Until 2026-12-05 Niro ran on a HostStronger VPS; see the log.
- **DNS:** `A` and `AAAA` records for `niro.nithron.com` pointing at the VPS.
- **Production application (Developer Portal, Niro):**
  - Redirect `https://niro.nithron.com/auth/callback`.
  - Both privileged intents on (Server Members and Message Content; this needs verification past 100 servers).
- **Alerts webhook:** a private `#ops-alerts` channel in the support server, with a webhook.
- **Backup key:** an age key pair made **off** the server (`age-keygen`). Keep the private key in the team's password manager.

**On the server:**

1. Install Docker Engine and the Compose plugin from Docker's apt repository, then turn on automatic security updates (`unattended-upgrades`).
2. Firewall: allow SSH, 80/tcp, 443/tcp and 443/udp, and nothing else. In `sshd_config`, turn off password login (once key login works) and root login.
3. Get the code at the release tag:
   ```sh
   git clone https://github.com/Nithron/Niro.git && cd Niro && git checkout v0.1.0
   ```
4. Make the settings files, all `chmod 600`:
   - `deploy/hosted/.env`, from `.env.example`. Put the age **public** key in `BACKUP_AGE_RECIPIENT`.
   - `deploy/hosted/secrets/discord_webhook_url`: the webhook URL, on one line.
5. Start:
   ```sh
   dc up -d --build
   ```
   Check that `dc ps` shows `migrate` exited 0 and everything else running.
6. Set up an external uptime check on `https://niro.nithron.com/` (any uptime service, every minute) that alerts by email. It covers the case where the whole server is down and can't alert by itself.

## Shared server

The Nithron VPS also runs the Nithron website. The rules there:

- **Don't disturb them.** The website is `caddy`, `nithron-form` and `nithron-stats.timer` (set up from the nithron-site repository). Niro's setup never restarts, upgrades or reconfigures them, and only adds firewall rules if it needs any (it doesn't: nothing of Niro's is published beyond `127.0.0.1`).
- **No Niro Caddy.** The host's Caddy holds ports 80 and 443, so `COMPOSE_PROFILES` leaves out `tls`. [`deploy/hosted/host-caddy.caddy`](../../deploy/hosted/host-caddy.caddy) goes to `/etc/caddy/sites.d/niro.caddy`, and the website's Caddyfile (in the nithron-site repository) has, at the top level:
  ```caddy
  import /etc/caddy/sites.d/*.caddy
  ```
  After changing the snippet: `caddy validate --config /etc/caddy/Caddyfile && systemctl reload caddy`. A reload doesn't drop connections.
- **Cloudflare:** `niro.nithron.com` is a proxied `A` record to the VPS, like the website. The snippet passes on `CF-Connecting-IP` so rate limits see each visitor, but only for connections from Cloudflare's address ranges, which are listed in the snippet. The server's ports are open to everyone, so anyone else is counted by the address they connect from. When Cloudflare changes its ranges (https://www.cloudflare.com/ips/), update the list.
- **The checkout** is `/opt/niro`. Images are built off the server and loaded with `docker save | ssh … docker load`, so a build never takes CPU from the website.
- **Docker** logs to json-file with rotation and uses `live-restore`, so a Docker upgrade doesn't stop the containers (`/etc/docker/daemon.json`).

## Deploy a release

1. Read the changelog. A new migration is applied by the `migrate` step.
2. Take a backup:
   ```sh
   dc exec backup sh /backup/backup.sh now
   ```
3. Build the image off the server (the website keeps the CPU), from a clean checkout of the release, and load it:
   ```sh
   docker build -f deploy/Dockerfile --build-arg VERSION=vX.Y.Z -t niro:vX.Y.Z .
   docker save niro:vX.Y.Z | gzip -1 | ssh root@<vps> 'gunzip | docker load'
   ```
4. Update the checkout on the server:
   ```sh
   git fetch --tags && git checkout vX.Y.Z
   ```
   Then set `NIRO_VERSION=vX.Y.Z` in `deploy/hosted/.env`.
5. Roll out:
   ```sh
   dc up -d --no-build migrate bot api
   ```
   Naming the services leaves the rest of the stack as it is. Until `secrets/discord_webhook_url` exists, a bare `dc up -d` would start Alertmanager without it, and Docker would create an empty directory at that path. `migrate` runs first, then `bot` and `api` restart. The bot reconnects with a fresh session, which takes a few seconds per shard. Gateway events during the restart are missed.
6. Watch for 15 minutes: `dc logs -f bot api`, the Grafana dashboard, and `#ops-alerts`.

## Roll back

- **The release had no new migration:** check out the previous tag, set `NIRO_VERSION` back, and run `dc up -d --no-build migrate bot api`. The previous image is still loaded on the server.
- **It had a migration:** the old code may not work with the new schema.
  1. Stop `bot` and `api`.
  2. Restore the backup from step 2 above ([backup and restore](backup-restore.md)).
  3. Deploy the previous tag.

  Data written since the backup is lost. So keep migrations additive (new tables and columns), so that most rollbacks are the first case.

## Rotate a secret

| Secret | How |
|---|---|
| Bot token | Developer Portal → Bot → Reset Token. Update `.env`, then `dc up -d bot` |
| OAuth client secret | Developer Portal → OAuth2 → Reset Secret. Update `.env`, then `dc up -d api`. Dashboard users sign in again |
| Postgres password | `dc exec postgres psql -U niro -c "ALTER USER niro PASSWORD '…'"`. Update `.env`, then `dc up -d` |
| Valkey password | Update `.env`, then `dc up -d valkey bot api`. Everyone is signed out of the dashboard |
| Grafana admin | Update `.env`, then `dc exec grafana grafana cli admin reset-admin-password '…'` |
| restic password (off-site copies only) | `dc exec offsite restic key add`, then `restic key remove <old id>`. Update `offsite.env` |
| Backup age key | Make a new pair and put the new public key in `.env`. **Keep the old private key for 28 days**, until the last dump encrypted with it is gone |
| Alerts webhook | Delete and recreate it in Discord, update `secrets/discord_webhook_url`, then `dc restart alertmanager` |

If a secret leaked, rotate it first, then read the logs for anything done with it.

## Alerts

| Alert | Meaning | First steps |
|---|---|---|
| `NiroDown` | Prometheus can't scrape `bot` or `api` | `dc ps`, `dc logs --tail 100 <service>`, `dc up -d` |
| `NiroShardDown` | A shard has been disconnected for 5 minutes | Check [discordstatus.com](https://discordstatus.com), then `dc logs bot | grep -i gateway`. If Discord is fine, `dc restart bot` |
| `NiroGatewayReconnecting` | Repeated full reconnects | Network trouble or a Discord incident. See [baselines](baselines.md#shard-resume) for normal behaviour |
| `NiroGatewayLatencyHigh` | Heartbeat above 1 s | Host CPU or network. Check node metrics in Grafana |
| `NiroDiscordRateLimited` | Discord answers 429 often | Grafana → "Discord 429s by route" shows the feature. A bug or a huge server |
| `NiroDiscordErrors` | Discord answers 5xx | Usually Discord's side. Watch discordstatus.com |
| `NiroAPIErrors` | More than 5% of API requests fail | `dc logs api | grep '"level":"ERROR"'` |
| `NiroRateLimiterDown` | The API can't reach Valkey for rate limits | `dc ps valkey`, `dc logs valkey` |
| `NiroDBPoolExhausted`, `NiroDBPoolWaiting` | Requests wait for database connections | Look for slow queries (`pg_stat_activity`). Raise `pool_max_conns` in the URL if the load is real |
| `NiroMemoryHigh` | More than 1.5 GB in one process | Compare with [baselines](baselines.md). Take a heap profile before restarting |
| `NiroJobStale`, `NiroJobFailing` | A background job stopped succeeding | `dc logs bot | grep <job name>`. Scheduler: temp-bans aren't lifted. Retention: data isn't deleted on time (privacy) |
| `NiroBackupMissing`, `NiroBackupNeverRan` | No good dump in 26 hours | `dc logs backup`, then `dc exec backup sh /backup/backup.sh now` |
| `NiroOffsiteCopyMissing` | Only with off-site copies on: dumps not copied off-site in 26 hours | `dc logs offsite`, `dc exec offsite restic snapshots` |
| `HostDiskLow`, `HostMemoryLow` | The VPS is running out | `docker system df`, `docker image prune`, old logs. Then resize the VPS |

## Off-site copies

Optional. Without them the encrypted dumps live only on the VPS, so losing the VPS loses its data. For a Discord bot that is an acceptable risk: servers keep their Discord-side setup (AutoMod rules, roles, channels) and can configure Niro again.

To turn them on:

1. Create a restic repository somewhere other than the VPS, preferably in the EU (for example a storage box over SFTP, or S3-compatible storage).
2. Make `deploy/hosted/offsite.env` from `offsite.env.example` (`chmod 600`).
3. Uncomment `COMPOSE_PROFILES=offsite` in `deploy/hosted/.env`, then `dc up -d`.
4. Copy once by hand (`dc exec offsite sh /offsite/offsite.sh now`) and check `dc exec offsite restic snapshots`.
5. Add the storage provider to the Privacy Policy's "Who else processes data" (`web/src/legal/privacy.md`).

## Regular checks

- **Monthly:** run the restore drill ([backup and restore](backup-restore.md#test-restores)) and note the date and result below.
- **Monthly:** `git pull` the base images by rebuilding (`dc build --pull && dc up -d`). Reboot the VPS if `/var/run/reboot-required` exists.
- **When a release changes the alert rules:** `dc restart prometheus alertmanager`.

### Log

| Date | What | Result |
|---|---|---|
| 2026-11-26 | First setup on the Nithron VPS: Docker 29.10.1 installed (no other service touched), `/opt/niro` at `39154b0`, Postgres, Valkey, migrations, backup, Prometheus, node_exporter and Grafana started. Bot, API and Alertmanager wait for the production credentials and the webhook | First encrypted dump taken and decrypted off the server (18 tables). Website, ai.nithron.com and Minecraft checked before and after |
| 2026-11-27 | The website's Caddyfile imports `/etc/caddy/sites.d/*.caddy`; production credentials saved; `bot` and `api` started | Certificate for `niro.nithron.com` obtained, dashboard and Discord login redirect work, bot online with 17 global commands, all Prometheus targets up. Website and Minecraft unaffected |
| 2026-11-28 | Deployed `b1ee270` (`v0.1.0-alpha.1-57-gb1ee270`: the Nithron identity and mark D). Backup first; no migration. A bare `up -d` also started Alertmanager while its webhook secret was missing, and Docker created an empty directory at `secrets/discord_webhook_url`. Alertmanager was stopped and removed, and the directory deleted. After the old app emoji were deleted in the Developer Portal, `bot` was restarted | Bot online with 17 commands and the seven new emoji uploaded. Cloudflare kept the old favicon up to 4 hours. Website, ai.nithron.com and Minecraft checked before and after |
| 2026-11-28 | Deployed `f75b526` (`v0.1.0-alpha.1-59-gf75b526`: Discord colour bars by state role, transcripts in the line identity) with `up -d --no-build migrate bot api`. Backup first; no migration | Bot online with 17 commands. Website and Minecraft checked before and after. Merged into `main` as #13 |
| 2026-11-28 to 29 | **The whole VPS was down about 16 hours.** The journal stops at 19:36 UTC on the 28th with no shutdown, and the next boot was at 11:37 UTC on the 29th. Prometheus has no samples in between. The cause isn't in the server's logs (provider, power or a hang) | Every Niro container came back by itself (`restart: unless-stopped`). Nobody was alerted: Alertmanager waits for the webhook, and an alert from the server itself can't report the server being down, so an external uptime check is needed |
| 2026-11-30 | **SSH is key-only** (Thiago's request). `/etc/ssh/sshd_config.d/00-0-key-only.conf` sets `PasswordAuthentication no`, `KbdInteractiveAuthentication no`, `PermitRootLogin prohibit-password` and `AuthenticationMethods publickey`. The name sorts before the provider's `00-hoststronger-ssh.conf`, which turns passwords on, because sshd keeps the first value it reads. A second session stayed open during the reload | `sshd -T` shows the four settings in effect. A fresh key login works; a password attempt for root or `deploy` gets `Permission denied (publickey)`. Website, Minecraft and the contact form stayed active. To undo, delete the file and run `systemctl reload ssh` |
| 2026-11-30 | Deployed `6873897` (`v0.1.0-alpha.1-67-g6873897`: the security review, #14) with `up -d --no-build migrate bot api`. Backup first; no migration. The new host snippet went to `/etc/caddy/sites.d/niro.caddy`; the old one is in `/root/niro.caddy.bak-2026-11-30`. `caddy validate` passed on the whole config before `systemctl reload caddy` | Bot online with 17 commands. `bot` and `api` run read-only with `cap_drop: [ALL]` and `no-new-privileges`. Dashboard 200 through Cloudflare. nithron.com (holding page), preview.nithron.com, ai.nithron.com and Minecraft unchanged before and after |
| 2026-12-05 | **Moved to the OVH VPS** `57.129.104.41`, on Thiago's word, after HostStronger powered the old VM off four times in a week. Thiago had already pointed DNS there, so the dashboard showed 525 until the move. Docker 29.10.1 installed from Docker's apt repository, with the same `daemon.json`. `/opt/niro` cloned at `6873897`, and `.env` streamed server to server. Then: old `bot` and `api` stopped; `pg_dump -Fc` piped into `pg_restore` on the new Postgres; the Grafana, Prometheus, backups and backup-metrics volumes copied with tar; the stack started without Alertmanager (`up -d --no-build migrate bot api backup prometheus grafana node-exporter`); `niro.caddy` installed with `caddy validate` before the reload. Valkey was not carried over (sessions and the message cache). The old stack is stopped with its volumes kept, and not deleted until Thiago says so | All 18 tables have the same row counts on both servers. Bot offline about one minute (10:08:00 to 10:08:55 UTC). Bot online with 17 commands. Dashboard 200 through Cloudflare, with a Let's Encrypt certificate. The website's sites and services on the new server unchanged. Minecraft (`idyllium`) had already been stopped and disabled on the old server at 09:47 UTC, before the move |
