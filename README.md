# tagoio-handler

Go-between of the TagoIO platform and the CSMS instances (neos-ocpp) of the Velo Energy charging pools, written in
Go with Svelte 5 pages.

- **TagoIO → CSMS.** The TagoIO dashboards' forms and buttons (rates, RFID cards, operator details, OCPP commands…)
  and each installation's MQTT meter trigger *external analyses*. The service receives them over TagoIO's realtime
  Server-Sent Events connection, turns them into typed events and streams them to the CSMS on `GET /api/stream`.
  It is an anti-corruption layer: the CSMS never sees TagoIO payloads.
- **CSMS → TagoIO.** The CSMS reports connector statuses and charging sessions; the service keeps the live state,
  stores the session history (for the audits), and writes the pool dashboards in each pool's TagoIO bucket.
- **Pages.** The public station page drivers open from the QR code of a station (status, payment link form, rates,
  instructions, terms), and the admin pages: eMSP dashboard with the QR posters, the summary of charges, energy and money
  of all the installations or of one, the stations that don't answer with the history of outages, the session audits
  with their XLSX export, and the Payter terminals (sent to the Payter CSMS as `manage_payter_terminal` events).
- **Housekeeping.** Keeps the TagoIO buckets below their record limit, purges old telemetry and backs the database
  up, for another server to collect. A daily job whose time a restart skipped runs once at startup, up to 10 minutes
  late.

## Layout

```
cmd/server/              Entry point: configuration, wiring, routes, graceful shutdown
internal/
  config                 Environment configuration, validated at startup (-check-config to only validate)
  tagoio                 TagoIO REST client (account and device calls, dry-run guard on writes)
  tagoio/realtime        TagoIO realtime (SSE) client of the external analyses
  analysis               Analysis handlers: TagoIO scope -> typed event + side effects
  events                 /api/stream event contract and broker
  chargepoints           Connector statuses (with the under-voltage quarantine) and charging sessions
  bucket                 A pool's TagoIO bucket by pool code (device-full recovery, validation toasts, cleanup)
  devices                Pool -> TagoIO device and token registry
  presence               Asks the CSMS which stations are connected, and corrects the ones that show otherwise
  pools                  Pool configuration cache (operator, rates, pre-authorization) and CSMS pool setup
  provisioning           CPO sign-up: pool device, and a new TagoIO user or the existing one of the email
  inspect                Read-only TagoIO inspection: devices, run users, per-pool consistency report
  maintenance, scheduler Bucket data checks, telemetry purge, backups; daily jobs in Europe/Madrid
  store                  SQLite (pure Go driver) with versioned migrations
  export                 Session audit workbook (XLSX)
  reports                Figures of the summary: reads the sessions and payments of the CSMS and decides what counts
  series                 Power and energy series of a session, for the chart of its email
  handlers               HTTP handlers (machine API, station page, admin pages and APIs)
  dto                    JSON contract of the pages -> frontend/src/lib/contract.gen.ts (tygo)
  webui                  Page shell and Vite assets (embedded with the "embedui" build tag)
frontend/                Svelte 5 pages (Vite, Tailwind CSS 4, Paraglide JS), one per src/pages/<page>
deploy/offsite-backup/   Scripts with which another server collects the backups
```

## Contracts with other services

| Endpoint | Caller | Notes |
| --- | --- | --- |
| `GET /api/stream` | neos-ocpp | SSE: per event an `id: <epoch>-<seq>` line and a `data: {"event": <type>, "data": {...}}` line, keep-alive every 15 s. A CSMS that reconnects with `Last-Event-ID` first gets the events of the last 30 s it missed, also across a restart of this service. Event shapes in `internal/events`, checked against the former Pydantic models. |
| `POST /v1/charge-point-update/{pool_code}/{station_name}/{connector_id}` | neos-ocpp | Connector status. |
| `POST /v1/charging-session-update/{pool_code}/{station_name}/{connector_id}` | neos-ocpp | Session start, meter values and end. |
| `GET /api/pools/{pool_code}` | neos-ocpp | Pool setup (creates the TagoIO device when missing, with the default configuration but no `operator_info`). |
| `GET /api/sessions/{pool_code}/{station_name}/{connector_id}/{transaction_id}/series` | neos-ocpp | Power and energy of a finished session, for the chart of its email: at most 96 steps over the 24 h before it last delivered energy, from the stored meter values. Optional `started_at`, and `stopped_at` with `energy` (Wh), add the readings the telemetry doesn't hold yet. 404 when there is nothing to chart. |
| `GET /api/payter-terminals` | neos-ocpp | Every Payter terminal, active or not: the Payter CSMS applies the list at startup, since the events sent while it was down are lost. |
| `POST /api/provision-cpo` | neos-notification-mgmt | CPO sign-up form (snake_case or the Google Form titles). The pool device goes first (it reserves the code); then the email gets a new user, or its existing user gets the pool's `group_id` tag (`user_existed`, `user_linked`, no `generated_password`). Each step's failure is in `device_error` / `user_error`; the pool is ready when `device_created` and `user_created` or `user_linked`. |
| `POST /v1/trigger-task/pool-variable-cleanup`, `POST /v1/trigger-task/backup`, `DELETE /v1/trigger-task/single-variable/{pool_code}/{variable}` | Operators (curl) | Background jobs answer 202. |
| `GET /api/tagoio/devices`, `GET /api/tagoio/pools/{pool_code}`, `GET /api/tagoio/users?email=&group_id=` | Operators (`server tagoio`) | Read-only TagoIO inspection, see [TagoIO account](#tagoio-account). Also under `/api/admin/tagoio/…` for the admin session. |

This service also calls the CSMS: the payments page of the eMSP dashboard (`/emsp-dashboard/payments`, API
`GET /api/admin/payments?from=&to=[&pool_code=]`, Europe/Madrid days) reads `GET /api/payments` from the first CSMS in
`CSMS_URLS` that answers, with the same Basic pair in reverse. Both production CSMS share one database, so the list is
the same from either; the second one only covers the first being down. When one answers after another didn't, the
payments and session pages name the one that didn't, and the log has a warning with the reason (a wrong name, port or
network). Without `CSMS_URLS` the page says it isn't configured. The rows carry no personal data (`internal/csms`, neos-ocpp `payment_history.py`).

It also asks every CSMS in `CSMS_URLS` once a minute which stations it has connected (`GET /api/stations`, same
credentials), and puts offline the ones that none has (`internal/presence`): the CSMS reports a station that drops, but
not one that was connected when the CSMS restarted and never came back. None is put offline when a CSMS doesn't answer,
restarted less than 5 minutes ago, or when more CSMS than those in `CSMS_URLS` are on the event stream. So `CSMS_URLS`
must list every CSMS. A connected station that shows as offline is put online, with its connectors unavailable until
they report.

The summary (`/emsp-dashboard/summary[/{pool_code}]`, API `GET /api/admin/reports/summary?from=&to=[&pool_code=]`) reads
`GET /api/sessions`, `GET /api/installations` and `GET /api/payments` from the first CSMS that answers, at most every 10
minutes and only when someone asks. When none answers it shows the last data, marked as old, or an error after a restart.
What counts is decided in `internal/reports`:

- A charge is a finished session with energy, up to 100 kWh. One with more (a wrong meter reading), with negative energy
  or never finished isn't a charge, and adds no energy or value; an attempt without energy is counted apart.
- The money collected is what was captured by card, VAT included, on the day its charge started. The value is what every
  charge costs at the installation's rates, also the free ones and those of RFID cards: it isn't an income.
- A charge is dated when the CSMS stored it. A period that hasn't ended is compared with the same part of the year before,
  and with nothing when there was no data yet. Whether an installation is free is only known for today.
- A charge is paid by card when money was captured. A payment that failed is only taken into account when the session has
  no RFID card of the installation: the CSMS links the payment its connector held to whatever session comes next.
- A station is in use when it is connected or had a charge in the last year. The CSMS also keeps the ones that were
  removed or never installed. An installation "stopped" when its last charge was from 30 days to a year ago.
- The rows that don't count, or don't match their cost or their payment, are listed under "Datos por revisar".

The stations page (`/emsp-dashboard/stations`, API `GET /api/admin/outages?from=&to=[&pool_code=]`, Europe/Madrid days)
shows the outages: disconnections and connector faults, recorded in `station_outage` since the first start with
migration 7. They are written together with the state they come from (`internal/store/outages.go`), so nothing is
recorded while this service is down, and the time a CSMS is down isn't an outage of its stations. The page warns when
the stations haven't been compared with the CSMS for 10 minutes. At every start the open outages are matched with the
stored state, in case an older version ran in between. A station that isn't back 5 minutes after its CSMS restarted is
offline since the restart and marked as such; those outages count as the station's only when they last over 90 minutes.
Outages under 5 minutes are only counted. `TEST_POOL_CODE` leaves the pool of the test laboratory out of the page, not
out of the record.

All of them use HTTP Basic with `APP_DEFAULT_USER` / `APP_DEFAULT_TOKEN`. The admin pages use a login form and a
signed session cookie (`APP_ADMIN_USER` / `APP_ADMIN_TOKEN`, `DASHBOARD_SECRET_TOKEN`).

## Development

Requirements: Go 1.27, Node 22 (see `frontend/package.json`).

```bash
cp .env.example .env            # Fill it in
npm --prefix frontend ci
npm --prefix frontend run dev   # Vite on :5173
```

```bash
APP_ENV=development API_PORT=8090 DRY_RUN=true go run ./cmd/server   # Browse http://localhost:8090
```

In development the server reads `.env` and loads the page scripts from Vite (hot reload). `DRY_RUN=true` logs the
events and the TagoIO writes instead of sending them; keep it on whenever the `.env` holds
production tokens.

Checks:

```bash
go vet ./... && go test ./...
npm --prefix frontend run check
go generate ./internal/dto      # After changing internal/dto: regenerates the TypeScript contract
```

The race detector needs cgo. Without a C compiler on Windows, run it in a container that reuses the local module cache
(`GOPROXY=off`: nothing is downloaded):

```bash
MSYS_NO_PATHCONV=1 docker run --rm -v "$(cygpath -w "$PWD")":/src -v "$(cygpath -w "$(go env GOMODCACHE)")":/go/pkg/mod:ro \
  -w /src -e GOPROXY=off -e CGO_ENABLED=1 golang:1.27 go test -race -count=1 ./...
```

The production image (`Dockerfile`) builds the pages, embeds them in the binary and runs it as a non-root user
with the database in `/data`.

### Tests of known bugs

A test of a bug that isn't fixed yet asserts the correct behaviour and ends with `testutil.KnownBug(t, ok, reason)`
(`internal/testutil`): it is skipped as `known bug: <reason>` while the bug is present, and fails once it is fixed, so
the call is replaced by a plain assertion in the same change as the fix. `go test -v ./... | grep "known bug"` lists
them. Their setup still fails with `t.Fatal`, so a broken test never hides as a skip.

`internal/testutil.FakeTagoIO` is an in-memory TagoIO API (devices, tokens, buckets, failures on demand) for the
tests of the registry, the buckets and the provisioning.

| Test | Bug |
|---|---|
| `realtime.TestWorkerBacksOffWhenTheStreamClosesAtOnce` | The reconnect backoff resets on every 200 |
| `handlers.TestStationPageOfAnUnknownPoolDoesNotReadTagoIO` | The public station page reaches TagoIO (and rescans the account) for any pool code |
| `handlers.TestWindowLimiterStaysBoundedWithManyClients` | The rate limiter has no upper bound per window |
| `devices.TestUnknownDeviceIsLookedUpAgainAfterAFailedRescan` | A device stays "unknown" for 10 minutes after a failed rescan |
| `bucket.TestReplaceKeepsTheOldValueWhenTheInsertFails` | `Replace` deletes before inserting |
| `bucket.TestARevokedDeviceTokenIsRefreshed` | A revoked device token is never fetched again |
| `provisioning.TestConcurrentFirstSetupsCreateOneDevice` | Two first-time setups of a pool create two MASTER devices |
| `provisioning.TestFormAcceptsANullDescription` | A null description, allowed by neos-notification-mgmt, fails the provisioning |

The frontend tests (`npm --prefix frontend test`, vitest with happy-dom, `frontend/vitest.config.ts`) follow the same
rule with `knownBug(context, reason, assertion)` from `frontend/src/test/knownBug.ts`: only assertion errors count as
"bug still present", and the components are mounted with Svelte's own `mount` (`frontend/src/test/render.ts`).

| Test | Bug |
|---|---|
| `AuditsApp > shows both sessions that share a transaction id` | The audits list is keyed by `transaction_id`, which repeats: the page doesn't render |
| `StationApp polling > shows the polled status when the answer is slower than the poll interval` | Each 5 s tick aborts the poll in flight |
| `StatusCard stop button > is enabled again for the next paid session` | The stop button stays "sent" for later sessions |

## Deploy

On the server, from the repository folder:

```bash
git pull --ff-only && docker compose up -d --build
```

neos-ocpp reconnects to `/api/stream` by itself. After a deploy, `docker logs -f tagoio-data-handler` should show
`TagoIO realtime: analysis connected` for the 8 analyses, then `Analysis: trigger received` for each dashboard action.
The MQTT meters (about every 90 s each) are only counted: an `Events: summary` line per pool at the top of every
hour, a warning when events were dropped or a meter sent none. Events published while no CSMS is connected (the seconds of a deploy) are kept for 30 s and replayed when it reconnects (`Events: published late`); `Events: no subscriber connected in time, event dropped` means one was lost.

## Backups

Every day at 21:15 (Europe/Madrid), if a device, a station or a session changed, and on the first day of each month in
any case, the service writes `tagoio_data_handler_backup_<date>.zip` next to the database and keeps the newest
`BACKUPS_TO_KEEP`. `POST /v1/trigger-task/backup` writes one at once. An archive gets its name when it is complete.

They are on the same disk as the database, so another server has to collect them: `deploy/offsite-backup` has the
scripts and how to install them. An archive holds the whole database, the TagoIO device tokens included.

To restore one, from the repository folder on the server:

```bash
unzip -d /tmp/restore tagoio_data_handler_backup_<date>.zip
docker compose stop
mkdir database_files/replaced && mv database_files/database.sqlite3* database_files/replaced/   # With its -wal and -shm
mv /tmp/restore/*.sqlite3 database_files/database.sqlite3
docker compose up -d
```

The sessions finished after the backup are then missing from this database, not from TagoIO nor from the CSMS.

### Notices

The service sends no notices of its own: it logs an error, for the monitoring of the logs to act on. Two need someone:

- `TagoIO realtime: analysis token rejected`, every 5 minutes until the token works again.
- `Maintenance: bucket close to the TagoIO record limit`, once per pool in each check (8:00 and 20:00). It is a single
  line, so a rule that waits for repeated errors misses it.

## Production data

`GET /api/admin/database/snapshot` downloads a zipped copy of the database
(`tagoio_data_handler_snapshot_<date>_<commit>.zip`) to inspect it locally, for example with `sqlite3`:
- It is consistent: `VACUUM INTO` includes the writes still in the WAL file.
- It has every table, with the TagoIO device tokens blanked.
- Open the address in a browser that is logged in to the eMSP dashboard, or call it with that session's cookie.
- One copy is made at a time; a second request meanwhile answers 409.

The copy is for reading only, and there is no upload. Data is corrected through the admin APIs, which each change one
thing and keep TagoIO in step. For example, `PUT /api/admin/audits/{session_id}/card-alias` with
`{"card_alias": "TPV Virtual"}` corrects the alias of a finished session in three places: the audits, its session page
and its pool's TagoIO history. `session_id` is the `rowid` of the session's `charging_session_history` row; the
session's export address, `/api/admin/audits/{session_id}/export`, shows it too.

`POST /api/admin/pools/{pool_code}/users` with `{"email": "..."}` gives the existing TagoIO user of that email
access to a pool: it ensures the pool's MASTER device (created without configuration when missing) and adds the
pool's `group_id` tag to the user, keeping its other tags. It answers the user's `group_ids`; calling it again is
harmless, and an unknown email answers 404 without touching anything.

### CPO management panel

`GET /panel` is the management panel of a pool, shown inside the CPO dashboard of TagoIO: each tab of the
dashboard has one Custom Widget (type iframe) whose URL is `https://<this service>/panel#general`, `#tarifas`,
`#cpo` or `#en-curso`. Without a hash the page shows its own tabs. The widget's data source must include a variable
of the blueprint device that always has a value (e.g. `load_balancing_mode`): TagoIO only reveals the selected
installation's device ID in the records it sends. Only this page drops `X-Frame-Options` and allows framing by
`*.tago.io` and `*.tago.run` (`Content-Security-Policy: frame-ancestors`).

Who may manage a pool is decided like the TagoIO access policy "Business manager": the page sends the TagoIO token
TagoIO gives the widget to `POST /api/panel/session` with the device ID. The service asks TagoIO whose token it is
(`GET /run/<TAGO_RUN_URL>/info` for a run user, `GET /account` for the account itself), reads the run user's
`group_id` tags with its own token, and only starts a session for a pool among them; the account itself manages
every pool. The session is signed with `DASHBOARD_SECRET_TOKEN`, lasts an hour and is bound to the pool; the TagoIO
token is neither stored nor logged. Every other panel API (`/api/panel/{device_id}/…`: overview, live stream,
history and its CSV, RFID cards, rates, installation power, load balancing mode, operator details, station reset)
needs `Authorization: Bearer <session>`. The changes go through the same actions as the TagoIO analyses
(`internal/poolactions`), so the CSMS gets the same events. The history is read from the bucket
(`charging_session_data`), which goes back further than this service's database. `TAGO_RUN_URL` defaults to
`neos.tago.run`.

### TagoIO account

The TagoIO account can be read without its token: the service reads it with its own token and never answers with a
token or a password. From a shell on the server (one-shot `ssh` included), `server tagoio` asks the running service
on `127.0.0.1` with the service credentials of the container's environment, and prints the JSON answer:

```bash
docker exec tagoio-data-handler /app/server tagoio pool 261001
docker exec tagoio-data-handler /app/server tagoio devices
docker exec tagoio-data-handler /app/server tagoio users -email user@example.com
docker exec tagoio-data-handler /app/server tagoio users -group-id 261001
```

From Windows, through the ssh-agent: `ssh -o BatchMode=yes root@<server> "docker exec tagoio-data-handler /app/server tagoio pool 261001"`.

- `pool <pool_code>` is the most useful view. It lists the pool's devices (named `MASTER-BUSINESS-<pool_code>` or
  carrying its `group_id` tag), the device the service has registered for it, the stations the service knows, the
  bucket's record count and the latest record of each configuration variable (`operator_info`, `rate_costs`,
  `max_installation_power`, `max_grid_power_consumption`, `load_balancing_mode`, `withholding_amount`), and the run
  users that carry its `group_id` or have the operator email of `operator_info`. Then come `findings`, the
  inconsistencies in plain words (no device, not registered, missing configuration, nobody sees the pool, the operator
  email's user in another pool…), and `errors`, the reads that failed (the rest is still filled in).
- `devices` lists every device of the account (tags, active, dates, last input, whether the service has it
  registered), and the registered pools whose device is no longer in the account.
- `users` lists the run users by email (case-insensitive) and/or `group_id` tag: name, email, company, tags, the
  `group_id` values, active, dates. One filter at least is required.

The inspection only reads: it never writes to TagoIO and never registers a device it finds (the bucket of an
unregistered device is read with the token TagoIO gives for it, which is not returned). An admin session reaches the
same answers under `/api/admin/tagoio/…`. Outside the container, `-base-url` points the command at another service,
e.g. a local one: `go run ./cmd/server tagoio -base-url http://localhost:8000 pool 261001`.

## History: migration from the Python service

The Python/FastAPI service (Jinja + HTMX pages, Socket.IO realtime) was replaced by this one in production on
2026-10-24, and its code was removed afterwards; it stays in the git history (last commit with it: `1b67d28`). TagoIO
turns off its Socket.IO realtime connection on 2026-11-19.

TagoIO's realtime SSE events carry the trigger in `{"channel", "payload": {...}}`; the captures are in
`internal/tagoio/realtime/testdata/` (decoded by `realtime.DecodeEvent`).

Still open:

- Capture each dashboard action once and replace the positional fields in `internal/analysis/handlers.go` with the
  variable names (only the OCPP request names and the captured `change_availability` and meter values are confirmed).
- Delete the unused `pay_start_transaction` / `pay_stop_transaction` analyses in TagoIO. The `.env` variables
  `API_VERSION`, `PAYMENTS_GW_DEVICE_TOKEN`, `TAGO_DATA_AMOUNT_*`, `TAGOIO_HANDLER_URL`, `TELEGRAM_*` and `TEST_*` are
  no longer read and can go.
- On the server, delete the image of the Python service (`docker image rm tagoio-data-handler`).
