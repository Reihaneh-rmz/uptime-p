# uptime-monitoring

A self-hosted Uptime Kuma monitoring stack, fronted by an Nginx reverse proxy,
with monitor definitions kept as YAML and applied automatically through a
small Go CLI. The same structure works for any application: swap in your own
YAML files under `monitors/` and nothing else needs to change.

The utility layer is pure Go and uses Logrus for structured logging. There are
no Python scripts or pip dependencies.

## Stack

- **Uptime Kuma** — the monitoring dashboard and check engine.
- **Nginx** — reverse proxy in front of Uptime Kuma (HTTP by default, with
  commented-out TLS scaffolding you can enable once you have certificates).
- **monitor-provisioner** — a Go CLI container that validates the YAML in
  `monitors/`, writes a reviewable JSON payload, and creates any monitors that
  don't already exist in Uptime Kuma.

## Quick Start

1. Create a local `.env` from the example and set a strong `UPTIME_KUMA_PASSWORD`:

```bash
cp .env.example .env
chmod 600 .env
```

2. Start the full stack (Uptime Kuma + Nginx + the monitor provisioner):

```bash
docker compose --env-file .env up -d --build
```

3. Open `http://localhost:8080` (Nginx) and log in with the
   `UPTIME_KUMA_USER`/`UPTIME_KUMA_PASSWORD` from `.env`. The admin account and
   the monitors in `monitors/` are created automatically by
   `monitor-provisioner` — no manual setup wizard step is needed.
4. Validate monitor configuration:

```bash
go run ./scripts validate
```

5. Preview monitor import:

```bash
go run ./scripts import --dry-run --include-todo
```

6. Generate a reviewable monitor payload:

```bash
go run ./scripts sync --include-todo
```

7. To apply manually instead of via the `monitor-provisioner` container:

```bash
export UPTIME_KUMA_URL=http://localhost:3001
export UPTIME_KUMA_USER=admin
export UPTIME_KUMA_PASSWORD=<strong-password>
go run ./scripts apply
```

`apply` logs into Uptime Kuma over its Socket.IO API and creates any monitor
that doesn't already exist there (matched by name). It's safe to re-run:
existing monitors are left untouched and only missing ones are added. Pass
`--include-todo` to also apply `#TODO` placeholder monitors. The
`monitor-provisioner` Docker Compose service runs `sync` followed by `apply`
automatically on `docker compose up`.

If `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` are set, `apply` also creates
(or reuses, on re-runs) a Telegram notification provider in Uptime Kuma and
attaches it to every monitor it creates, so down/up alerts reach Telegram
without any manual dashboard setup. Monitors created before these were set are
not retroactively updated.

Set `LOG_LEVEL=debug` for verbose CLI logs, or `LOG_FORMAT=text` for
human-readable logs. The default is JSON logs.

## Folder Structure

```text
.
├── docker-compose.yml
├── .env.example
├── nginx/
│   ├── conf.d/
│   └── certs/
├── uptime-kuma/
├── monitors/
│   ├── example/
│   └── templates/
├── scripts/
└── outputs/
```

## Scripts

- `scripts/monitorctl.go`: Go CLI with `validate`, `import`, `sync`, and `apply` subcommands.
- `scripts/monitorlib.go`: Shared Go monitor parser, validator, and payload mapper.
- `scripts/kuma_client.go`: Minimal Socket.IO client used by `apply` to talk to Uptime Kuma (it has no REST API for monitor management).
- `scripts/backup-uptime-kuma.sh`: Snapshots the Uptime Kuma data directory to a timestamped tarball and prunes old backups.
- Logrus powers structured CLI logging through `LOG_LEVEL` and `LOG_FORMAT`.

## Example Monitors

`monitors/example/` ships with monitors that hit public, safe-to-poll test
endpoints so the stack works out of the box with no configuration:

- `homepage.yaml` — `https://example.com` (a stable domain reserved for
  documentation and testing).
- `api.yaml` — `https://httpbin.org/status/200` (GET) and
  `https://httpbin.org/post` (POST), a public HTTP testing service.
- `todo.yaml` — a `#TODO` placeholder monitor demonstrating the convention for
  endpoints you haven't wired up yet; skipped unless `--include-todo` is passed.

Replace these with your own application's endpoints before relying on this
for real monitoring.

## Adding A New Application

Create a new directory under `monitors/`, copy `monitors/templates/http-monitor.yaml`, and edit the values:

```text
monitors/
├── example/
├── my-app/
└── another-app/
```

No script changes are required.

## Nginx and TLS

Nginx runs as its own container and reverse-proxies to `uptime-kuma:3001`
inside the Docker network, forwarding the WebSocket upgrade headers Uptime
Kuma needs for its Socket.IO connection. By default it serves plain HTTP on
`NGINX_HTTP_PORT` (`8080`).

To enable HTTPS: place `fullchain.pem` and `privkey.pem` in `nginx/certs/`,
then uncomment the `server { listen 443 ssl; ... }` block in
`nginx/conf.d/default.conf` and restart the `nginx` service.

## Alerting

Telegram alerting is wired up automatically when `TELEGRAM_BOT_TOKEN` and
`TELEGRAM_CHAT_ID` are set (see `.env.example`). For other providers (SMTP,
Slack, Discord, etc.), configure them directly in the Uptime Kuma dashboard
after deployment and apply them to the monitors you care about.

## Deployment

```bash
git clone <YOUR_REPO_URL> uptime-monitoring
cd uptime-monitoring
cp .env.example .env
chmod 600 .env
nano .env   # set UPTIME_KUMA_PASSWORD and the rest
docker compose --env-file .env up -d --build
```

Re-deploy after pulling changes with `docker compose --env-file .env up -d --build`.

### Useful debug commands

```bash
docker compose ps
docker compose logs -f uptime-kuma nginx monitor-provisioner
docker compose up -d --build monitor-provisioner   # re-run the provisioner only
go run ./scripts validate                           # check monitor YAML locally
./scripts/backup-uptime-kuma.sh                     # back up the Uptime Kuma data directory
```

## License

MIT — see [LICENSE](LICENSE).
