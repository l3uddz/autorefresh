# autorefresh

Autorefresh finds Plex movies and shows with missing metadata and asks Plex to refresh them on a schedule. It runs beside [autoscan](https://github.com/l3uddz/autoscan) and includes an optional web dashboard.

The project is in early development.

## Features

Autorefresh works with Plex movie libraries (`tv.plex.agents.movie`) and show libraries (`tv.plex.agents.series`) on one or more servers.

- It finds movies and shows that are unmatched, or that have no summary, poster, or background art. For a matched show, it also finds regular episodes that are unmatched or have no summary. Specials in season 0 do not count.
- It refreshes one item at a time. It never starts a "Refresh All Metadata" of a whole library.
- It waits `minimum-age` before it touches a new item, and it waits `refresh-delay` between items. If an item stays incomplete, it waits longer before each new try.
- It fixes an unmatched item when its folder or file name holds an ID, such as `{tmdb-747059}`, `[imdb-tt19120100]`, or `(tvdb-463649)`. If you set `tmdb-token`, it can also use TMDB to find the right match.
- It flags a movie whose folder or file name holds an ID that Plex does not list for its match (reason `mismatched`). Autorefresh does not change the match by itself. You fix it in the dashboard.
- It has an optional web dashboard. You can watch runs, see incomplete and fixed items, refresh many items at once, and fix matches by hand.

## Dashboard

![The Items dashboard with the Attention queue, poster artwork, and the selected item details and history](docs/screenshots/items.png)

Screenshots show the running dashboard with sample library data and generated artwork.

<details>
<summary>More dashboard screenshots</summary>

Status shows server health, live progress, recently fixed items, and recent runs.

![Status dashboard showing two servers, a running scan, and recent fixes with posters](docs/screenshots/status.png)

Fix match shows candidate posters, Plex scores, and evidence from the last automatic match attempt.

![Fix match dialog with candidate artwork, title and folder ID evidence, and the last automatic decision](docs/screenshots/fix-match.png)

Runs shows run history and results across servers.

![Runs table showing manual and scheduled runs, results, and one failed run](docs/screenshots/runs.png)

Items on a phone keeps the tabs, filters, and posters in a single column.

<img src="docs/screenshots/phone.png" alt="Phone layout of the Items dashboard with filter controls and the Attention queue" width="390">

</details>

The dashboard has three pages:

- Status: server health, live run progress, and manual runs.
- Items: Attention, Fixed, and Stopped queues with search, filters, bulk actions, and manual Fix Match.
- Runs: run history and per-item outcomes.

Click a row in a table or a list to open its details. Messages about an action close after 5 seconds. A message stays open while your pointer is on it.

To enable the dashboard, add a `ui` section to `config.yml`:

```yaml
ui:
  listen: ":7380"          # in Docker keep ":7380", on a bare host use "127.0.0.1:7380" behind a local reverse proxy
  username: admin          # optional, set both username and password for HTTP Basic auth
  password: change-me
```

The dashboard stays off when `--once` or `--dry-run` is set.

Without `username` and `password`, anyone who can reach the dashboard can use it. Open it only on a trusted network, or put a reverse proxy with a login in front of it. If the traffic leaves a trusted network, use HTTPS on the reverse proxy.

If the reverse proxy connects to autorefresh over plain HTTP, pass the original `Host` header. If you serve the dashboard at a sub-path such as `/autorefresh/`, redirect `/autorefresh` to `/autorefresh/`.

### Wrong movie matches

A movie with the reason `mismatched` has a pink badge. Its detail page shows the ID in the path and the IDs that Plex lists. To fix it:

- Click Refresh now. Autorefresh searches Plex for the ID in the path. If the search finds another movie, autorefresh applies that match.
- To fix many movies at once, select them in the Items table and click Refresh. Autorefresh handles each selected movie as it handles one.
- If the search finds the current match, the match is right. The path holds another ID of the same film, for example an old IMDb ID. Autorefresh then remembers that the match is right and stops the flag.
- Use Fix match to choose the match yourself. Autorefresh remembers the match that you apply, also when it is the current match.

If the match or the IDs in the path change later, autorefresh compares them again.

## Docker

CI publishes `l3uddz/autorefresh` to Docker Hub for `linux/amd64`, `linux/arm64`, and `linux/arm/v7`. Use `latest` or `<version>` for releases, or `main` for the latest commit on `main`.

Mount a folder at `/config`. It holds `config.yml`, `autorefresh.db`, and `activity.log`.

- The container runs as the user `65532:65532`. Set `--user` (or `user:` in Compose) to the owner of the `/config` folder.
- Set `TZ` to the time zone of your `schedule`.
- For the dashboard, set `ui.listen: ":7380"` and publish port `7380`. Use `127.0.0.1:7380:7380` if only a reverse proxy on the same host connects to it.

Docker Compose:

```yaml
services:
  autorefresh:
    image: l3uddz/autorefresh:main
    container_name: autorefresh
    restart: unless-stopped
    user: 1000:1000
    environment:
      - TZ=Europe/London
    ports:
      - 7380:7380  # remove if ui.listen is not set
    volumes:
      - /opt/autorefresh:/config
```

Docker CLI:

```sh
docker run -d --name autorefresh \
  --user 1000:1000 \
  -e TZ=Europe/London \
  -p 7380:7380 \
  -v /opt/autorefresh:/config \
  l3uddz/autorefresh:main
```

## Configuration

Place `config.yml` in `/config` (Docker), next to the binary, or in `~/.config/autorefresh` on Linux. If the file is missing or empty at startup, autorefresh waits until it appears.

```yaml
schedule: "0 * * * *"
minimum-age: 24h
refresh-interval: 24h
max-refresh-interval: 168h
cache-refresh: "0 3 * * 0"
oversample: 48h
refresh-delay: 5s
max-refreshes-per-run: 100
ignore-reasons: []
tmdb-token: ""
history-retention: 720h

ui:
  listen: ""                  # set to ":7380" to enable the dashboard
  username: ""
  password: ""

plex:
  - name: main
    url: https://plex.example.com
    token: XXXX
    timeout: 30s
    libraries:
      - Movies
      - TV
```

Only `plex` is required. Every other key is optional and falls back to its default.

| Key | Default | Description |
| --- | --- | --- |
| `schedule` | `0 * * * *` | Cron expression for scheduled runs (uses local time or `TZ`) |
| `minimum-age` | `24h` | Skip items added less than this long ago |
| `refresh-interval` | `24h` | Initial wait between refresh attempts on one item |
| `max-refresh-interval` | `168h` | Longest wait after exponential backoff (24h, 24h, 48h, 96h, then 168h with defaults) |
| `cache-refresh` | `0 3 * * 0` | Cron expression for full library reads (runs on the first `schedule` run at or after this time) |
| `oversample` | `48h` | Extra lookback window for incremental library reads |
| `refresh-delay` | `5s` | Delay between items on the same server |
| `max-refreshes-per-run` | `100` | Maximum items handled per server per run (`0` for no limit) |
| `ignore-reasons` | `[]` | Reasons that never trigger a refresh (listed below) |
| `tmdb-token` | `""` | Optional TMDB API Read Access Token (not the short API key) for Fix Match fallbacks |
| `history-retention` | `720h` | How long dashboard item and run history is kept |
| `ui.listen` | `""` | Dashboard address as `host:port` (empty disables the dashboard) |
| `ui.username` | `""` | Optional HTTP Basic auth username (set together with `ui.password`) |
| `ui.password` | `""` | Optional HTTP Basic auth password (set together with `ui.username`) |

Each entry under `plex` configures one Plex server:

| Key | Required | Default | Description |
| --- | --- | --- | --- |
| `name` | yes | none | Unique server label. Renaming it removes the old cache and history on the next run |
| `url` | yes | none | `http` or `https` server URL (path allowed, no userinfo, query, or fragment) |
| `token` | yes | none | Plex server token (use `https` outside a trusted network) |
| `libraries` | no | all supported | Optional list of library titles to include |
| `timeout` | no | `30s` | Timeout for each request to this server, also for the live details of an item on the dashboard |

Valid values for `ignore-reasons`: `unmatched`, `no-summary`, `no-poster`, `no-art`, `episode-no-summary`, `episode-unmatched`, and `mismatched`.

Durations use Go units such as `s`, `m`, and `h` (write 7 days as `168h`). Unknown keys fail validation.

## Command line

| Flag | Environment variable | Default | Description |
| --- | --- | --- | --- |
| `--config` | `AUTOREFRESH_CONFIG` | `config.yml` | Configuration file path |
| `--database` | `AUTOREFRESH_DATABASE` | `autorefresh.db` | SQLite database file path |
| `--log` | `AUTOREFRESH_LOG` | `activity.log` | Rotated log file path (5 MB, 5 backups, 14 days) |
| `-v`, `--verbosity` | `AUTOREFRESH_VERBOSITY` | `0` | Log level: `0` info, `1` debug, `2` or more trace |
| `--dry-run` | `AUTOREFRESH_DRY_RUN` | off | Read Plex, update the cache, and log planned actions without sending refresh or match requests |
| `--once` | `AUTOREFRESH_ONCE` | off | Run one check and exit |
| `--version` | none | none | Print version information and exit |

If `config.yml` is next to the binary, the default files are in that folder. Otherwise they are in `~/.config/autorefresh` on Linux. In Docker, they are in `/config`. Logs go to the terminal and to the log file. Autorefresh never writes tokens or server URLs to the log.

Keep the database file (`autorefresh.db`) on a local disk, not on a network share such as NFS or SMB. Autorefresh gives free space in the database back to the disk after a run.

To test your configuration without changing anything in Plex:

```sh
autorefresh --once --dry-run
```

A dry run still updates the database, but it records no history.

## Good to know

- After autorefresh sends a request for an item, the item shows as `waiting` for a short time. Plex can still apply the request after it answers.
- If a proxy in front of Plex redirects requests, refresh and match requests fail.
- Do not run two autorefresh processes on the same database at the same time, for example a `--once` run from cron beside the service.

## Upgrade

Stop every autorefresh process that uses the database before you upgrade. A new version updates the database when it starts. An older version cannot open a database that a newer version updated.

## Build from source

Install [mise](https://mise.jdx.dev), then build the binary with the embedded dashboard:

```sh
mise install
mise run build
```

The binary is written to `dist/autorefresh_<os>_<arch>/`. A plain `go build ./cmd/autorefresh` needs no Node.js and builds without the embedded dashboard UI.

## License

[MIT](LICENSE)
