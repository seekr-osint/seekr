<p align="center">
  <img src="./web/public/seekr-logo.png" width="200" alt="seekr" />
</p>

<p align="center">
  A self-hosted workspace for collecting, checking and organizing OSINT data.
</p>

<p align="center">
  <img alt="License" src="https://img.shields.io/github/license/seekr-osint/seekr">
  <img alt="CI" src="https://img.shields.io/github/actions/workflow/status/seekr-osint/seekr/ci.yml">
  <img alt="Last commit" src="https://img.shields.io/github/last-commit/seekr-osint/seekr">
</p>

<img src="./docs/screenshot-light.png" alt="A person in seekr, showing found accounts waiting for review" />

seekr keeps everything you learn about a person in one place: identifiers, online accounts,
relations, organizations, pictures and notes. It runs the lookups itself (username scans,
email, phone, IP and domain lookups and more) and stores the results next to the data they
belong to. It is a single binary with an embedded web interface and a SQLite database.
None of its features need an API key.

## Features

**People and data**

- **People** are targets or sock puppets. Each has a profile (name, aliases, birthday,
  gender, nationality and so on), tags, and free-form notes.
- **Identifiers** are typed: email, phone, username, IP, address, domain, website,
  occupation, education, hobby, club, vehicle, crypto wallet, document, location and other.
  Each one records where it came from, a confidence level and optional start/end dates.
  Emails, phone numbers, IPs and domains can be looked up in place, and the result is stored
  with the identifier.
- **Accounts**: scan a username on 38 built-in services. Found accounts wait for you to
  confirm or reject them. Rejected accounts are not suggested again. When you re-check an
  account, seekr keeps a history of every profile change, including display name, bio,
  picture and fields. You can save profile pictures to the person's media.
- **Relations** between people (partner, family, colleague, "alias of", …) and
  **organizations** with roles and dates.
- **Media gallery** per person: upload images, add them from a URL or save them from accounts,
  and pick one as the profile picture.
- **Graph** of people, organizations, relations, and identifiers that several people share.
- **Map** of geolocated IP addresses.
- **Markdown report** per person, plus **export/import** of the whole database as JSON.
  The import also accepts databases from the old seekr version.

**Tools.** Each tool also works on its own, and its results can be saved to a person:

| Tool | What it does |
|---|---|
| Username scan | Checks a username on every built-in and custom service |
| Email lookup | MX and provider, disposable check, Gravatar, PGP keyservers, GitHub commits, some account checks, breaches (XposedOrNot) |
| Phone lookup | Offline: country, region, original carrier, line type, time zones; links to messengers and lookup sites |
| IP lookup | Geolocation, network owner via RDAP, reverse DNS |
| Domain & WHOIS | DNS records, RDAP registration, subdomains from certificate transparency, raw WHOIS |
| GitHub emails | Author addresses from a user's public commits |
| Search & dorks | Query builder for search operators; run the query here or open it in Google, Bing, DDG, Yandex or Brave |
| Telegram channels | Public channel info and message history, no account needed |
| Wayback Machine | Archived snapshots of a URL |
| Temp mail | Disposable inbox (mail.tm) |
| Sock puppet | Generates a consistent fake identity and saves it as a sock-puppet person |

**Workspace**

- **Guide**: about 100 external lookup sites, filterable by country and by input type.
- **Desktop**: open several tools side by side in movable, resizable windows.
- Light and dark themes with a choice of accent color.
- Optional multi-user login.

## Install

Download a binary from the [releases](https://github.com/seekr-osint/seekr/releases) and run:

```bash
seekr serve
```

Then open http://127.0.0.1:8569. Add `--browser` to open it automatically.

With Docker:

```bash
docker run -p 127.0.0.1:8569:8569 -v seekr-data:/data -v seekr-config:/config ghcr.io/seekr-osint/seekr
```

### Build from source

You need Go 1.24+ and Node.js 20+.

```bash
make build      # builds web/ and then bin/seekr with the frontend embedded
make test       # go vet, go test, frontend type check
```

For development, run the API with `make dev` and the frontend with hot reload in another
terminal:

```bash
cd web && npm install && npm run dev
```

Vite serves the frontend on http://localhost:5173 and forwards `/api` to the Go server.

## Command line

```
seekr serve [--listen addr] [--data dir] [--browser] [--debug]
seekr scan <username> [-json] [-all] [-services GitHub,Reddit]
seekr export [file]           # whole database as JSON (stdout by default)
seekr import <file>           # seekr export or an old seekr database export
seekr user add <name>         # create a login user
seekr config init|path
seekr version
```

## Configuration

| | Linux | macOS | Windows |
|---|---|---|---|
| Config (`config.toml`, `services.json`) | `~/.config/seekr` | `~/Library/Application Support/seekr` | `%AppData%\seekr` |
| Database (`seekr.db`) | `~/.local/share/seekr` | `~/.local/share/seekr` | `%LocalAppData%\seekr` |

To use other locations, set `SEEKR_CONFIG_DIR` and `SEEKR_DATA_DIR`. To use another
database location, set `general.data_dir` in the config. Running `seekr config init` writes
the default config. You can also change most options under Settings → Server.

```toml
[server]
listen = "127.0.0.1:8569"

[general]
browser = false
data_dir = ""

[auth]
enabled = false

[scan]
workers = 16
timeout_seconds = 15
proxy = ""        # e.g. socks5://127.0.0.1:9050 to route lookups through Tor
user_agent = ""
```

A GitHub token (Settings → Lookups) is optional. It raises GitHub's rate limits. The token
stays in the database and is never sent to the browser.

### Custom account services

You can add services to the username scan without writing code. Edit them in Settings →
Account services, or put them in `services.json` in the config directory. A custom service
replaces a built-in service with the same name.

```json
[
  {
    "name": "Example Forum",
    "category": "forum",
    "url": "https://forum.example.com/u/{{pathesc .Username}}",
    "check_url": "https://forum.example.com/u/{{pathesc .Username}}.json",
    "username_regex": "^[a-z0-9_]{3,20}$",
    "exists": { "status": [200], "json_path": "user.username" },
    "info": {
      "display_name": "json:user.name",
      "bio": "json:user.bio_raw",
      "avatar": "json:user.avatar_url",
      "fields": { "location": "json:user.location" }
    },
    "test": "admin"
  }
]
```

- `url`, `check_url`, `headers` and `body` are Go templates with `{{.Username}}`. The helpers
  `pathesc`, `urlquery`, `lower`, `upper` and `json` are available.
- `exists` sets conditions that must all hold:
  - `status`
  - `body_contains`
  - `body_absent`
  - `json_path`
  - `final_url_absent`
- The values in `info` are extractors:
  - `json:a.b.0.c`
  - `meta:og:image`
  - `css:selector` or `css:selector@attr`
  - `regex:(capture)`

  To try another extractor when one finds nothing, join them with ` || `.
- `test` is a username known to exist. It is used by `make test-live`.

`make test-live` checks every built-in service against the real sites. Sites change often,
so run it before a release.

## Security

seekr is meant to run on your own machine.

- By default it listens only on `127.0.0.1`. It rejects requests whose `Host` header isn't
  local, which blocks DNS rebinding. It sends no CORS headers, and it requires a custom
  header on every request that changes data, which blocks CSRF.
- Before listening on another interface, enable `auth.enabled`. Passwords are hashed with
  bcrypt, and sessions use `HttpOnly`, `SameSite=Strict` cookies. On the first start with
  login enabled, the web interface asks you to create the first user.
- Lookups contact third-party services directly from your machine. Set `scan.proxy` if that
  matters for your investigation.

## Migrating from the old seekr

The old Go/BadgerDB version and its API are gone. To move your data, export it from the old
version and run `seekr import <file>` (or use Settings → Data → Import). Each person becomes
a person with typed identifiers:

- emails, phone numbers, IPs, addresses, clubs and similar fields become identifiers of
  those types
- accounts are imported as confirmed accounts, and pictures go to the person's media
- fields without a counterpart (kids, pets, military and so on) are appended to the notes
- every imported person is tagged `imported`

## Issues addressed by this rewrite

Implemented:

- Database and data:
  - #576 database versioning
  - #462 database lock errors (SQLite with WAL)
  - #435 database location in the config folder
  - #590 / #591 organizations
  - #62 partner field as relations
  - #323 occupation field as dated occupation identifiers
- Accounts:
  - #523 custom account adding
  - #600 text/template for services
  - #35 more services
  - #120 profile picture and bio for account services
  - #72 render GitHub fields
  - #68 profile picture history (full profile history)
  - #580 account scanning tests (plus a live test suite)
- Lookups and tools:
  - #272 email to GitHub profile
  - #85 breach lookup
  - #245 phone number lookup links
  - #415 / #412 / #614 geolocate and map IPs
  - #84 Telegram channel history
  - #159 search, and #619's dork builder
  - #184 temp mail
  - #416 fake identity manager
- Web interface:
  - #611 graph view
  - #63 image gallery
  - #607 color themes separate from style
  - #124 responsive design
  - #625 404 page
  - #632 screenshot in the README
- Users and releases:
  - #616 multiple users
  - #5 / #601 one binary with a simple CLI
  - #602 / #592 working releases via GoReleaser

Not done, because they are tied to the old stack, superseded or out of scope:

- Tied to the old stack or stack proposals:
  - #650 Rust
  - #641 Svelte
  - #636 htmx
  - #635 / #589 ts-gen
  - #628 / #627 old test helpers and Fiber
  - #608 / #644 seekrstack
  - #629 source maps (the Vite dev server serves sources)
  - #574 / #475 card and info API calls
- Out of scope or no longer possible:
  - #2 YouTube download
  - #94 dotfile scanning
  - #606 TikTok account by email (no reliable method without an API key)
  - #528 GitHub Pages site
  - #645 duplicate

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[GPL-3.0](LICENSE)
