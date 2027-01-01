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
None of its core features need an API key; a few optional integrations do.

AI clients such as Claude can work with seekr directly through its built-in
[MCP server](#ai-clients-mcp), or seekr can run the research itself with any
OpenAI-compatible model API ([built-in AI agent](#built-in-ai-agent)). Either way, with
guardrails: everything the AI adds is marked as a suggestion for you to review.

## Features

**People and data**

- **People** are targets or sock puppets. Each has a profile (name, aliases, birthday,
  gender, nationality and so on), tags, and free-form notes. The search on the
  People page also looks inside the notes and shows the matching line. Every saved version
  of the notes is kept (up to 100 per person), so an older one can be restored or the
  history cleared. Reports of AI clients on their work are kept in a separate AI log.
- **Identifiers** are typed: email, phone, username, IP, address, domain, website,
  occupation, education, hobby, club, vehicle, crypto wallet, document, location and other.
  Each one records where it came from, a confidence level and optional start/end dates.
  Emails, phone numbers, IPs and domains can be looked up in place, and the result is stored
  with the identifier.
- **Accounts**: scan a username on 40 built-in services, plus over a thousand more from the
  [site lists](#site-lists-sherlock-maigret-whatsmyname) of Sherlock, Maigret and
  WhatsMyName if you enable them. Found accounts wait for you to
  confirm or reject them. Epic Games has no public check, so usernames have a link that copies
  the name and opens epic-lookup.com for a search by hand. Rejected accounts are not suggested again. When you re-check an
  account, seekr keeps a history of every profile change, including display name, bio,
  picture and fields. It also keeps a copy of each profile picture, so old pictures stay
  visible after they are replaced (Settings turns this off). You can save profile pictures to
  the person's media. For YouTube accounts seekr can
  [download the channel's videos](#channel-videos).
- **Relations** between people (partner, family, colleague, "alias of", …) and
  **organizations** with roles and dates.
- **Media gallery** per person: upload images, add them from a URL or save them from accounts,
  and pick one as the profile picture.
- **Graph** of people, organizations, relations, and identifiers that several people share.
- **Map** of geolocated IP addresses, photos with GPS positions and places written as
  coordinates.
- **Image analysis**: EXIF metadata and GPS positions (shown on a map), perceptual hashes
  to find the same picture on other people, and reverse image search (links to the search
  engines, or copies on other pages through Google Cloud Vision with your own key). It finds
  copies of the same picture, also cropped or edited ones. A separate **face match** detects
  faces in a picture and compares them only against the **confirmed** photos of people already
  in your case, to flag when a picture may show someone you already have — even with glasses
  on or off, or across ages, when the opt-in recognizer is built in (see
  [Face recognition](#face-recognition)). It runs locally with no external service, pictures
  found by automated discovery wait for review before they are trusted as references, every
  match is a lead to verify rather than proof, and it compares only against your own case.
- **Video analysis**: transcript, speakers, readable text and location clues of an Instagram
  reel, a TikTok, a YouTube video or an uploaded file ([below](#video-analysis)).

**Cases, evidence and reports**

- **Cases** group the people of one investigation. Each case records its **purpose and
  legal basis**, a retention date (seekr reminds you to purge the case afterwards), an
  optional **proxy** used for every lookup about its people (e.g. Tor), and its visibility:
  members-only cases and their people are hidden from other non-admin users.
- **Timeline** of everything that happened in a case: identifiers and accounts found,
  captures, profile changes and your own events.
- **Evidence capture**: save a web page with its HTML, a screenshot (with Chromium
  installed) and a SHA-256 hash, the time and who captured it.
- **Reports**: HTML reports for a person or a case, printable or as PDF (with Chromium),
  plus the Markdown report per person.
- **Exports**: the whole database as JSON, CSV per type, a link list for Maltego or Gephi,
  STIX 2.1 for MISP/OpenCTI, and encrypted backups.
- **Importers** for Sherlock, Maigret and SpiderFoot results, besides seekr's own exports and
  databases from the old seekr version.

**Automation**

- **Expand**: follow the identifiers of a person automatically (email → accounts,
  username → scan, website → domain, account fields → new identifiers, …) with limits on
  depth and the number of lookups. Everything found lands in a **review queue**.
- **Monitors** re-check accounts, usernames, domains, Telegram channels and Wayback
  snapshots on a schedule and raise **alerts** in the UI, by webhook (Slack, Discord,
  Mattermost, ntfy, …) or by email.
- **Possible links**: people sharing identifiers, usernames or near-identical pictures are
  suggested as relations, and duplicates can be **merged**.
- **Transaction links**: looking up a crypto wallet identifier reads its recent
  transactions (mempool.space, litecoinspace.org, Blockscout, BlockCypher; no API keys).
  Counterparties that are wallets of other people are marked, suggested as possible links
  and drawn as "transactions" edges in the graph. Exchange batches and CoinJoins with more
  than 20 parties are skipped; an exchange's address can still appear as a counterparty.

**Tools.** Each tool also works on its own, and its results can be saved to a person:

| Tool | What it does |
|---|---|
| Username scan | Checks a username on every built-in and custom service |
| Email lookup | MX and provider, disposable check, Gravatar, PGP keyservers, GitHub commits, some account checks, breaches (XposedOrNot) |
| Phone lookup | Offline: country, region, original carrier, line type, time zones; links to messengers and lookup sites |
| IP lookup | Geolocation, network owner via RDAP, reverse DNS |
| Domain & WHOIS | DNS records, RDAP registration, subdomains from certificate transparency, raw WHOIS |
| GitHub emails | Author addresses from a user's public commits |
| GitHub dotfiles | Scans a user's public dotfiles repositories for secrets and personal data committed by mistake: private keys, API tokens, cloud credentials and email addresses |
| Search & dorks | Query builder for search operators; run the query here (optional API engines first: SearXNG, Brave Search API, Google Programmable Search; then DuckDuckGo with fallback to Google, Bing, Brave and Mojeek; hits that ignore quoted phrases or `site:` are dropped and the engine counts as failed) or open it in Google, Bing, DDG, Yandex, Brave or Mojeek |
| Telegram channels | Public channel info and message history, no account needed |
| Wayback Machine | Archived snapshots of a URL |
| Temp mail | Disposable inbox (mail.tm) |
| Sock puppet | Generates a consistent fake identity and saves it as a sock-puppet person |
| Username permutations | Likely usernames and email addresses for a name, offline |
| Breaches & leaks | Have I Been Pwned and Intelligence X (API keys) |
| Image analysis | EXIF/GPS, similar images and faces matched against people in the case, reverse image search |
| Video analysis | Downloads a video or takes an upload; transcript, who says what, where it was filmed ([below](#video-analysis)) |
| Company search | Legal entities from GLEIF, and OpenCorporates with a token |
| Crypto wallet | Balance of a Bitcoin, Ethereum (incl. ERC-20 tokens), Litecoin or Dogecoin address, and the addresses it transacted with |
| Document metadata | Authors, last editors, comment authors, software and dates in PDF, Word, Excel, PowerPoint and OpenDocument files |
| Code & paste search | An email, username, domain or phone number in public code (GitHub with a token, grep.app) and Pastebin dumps (psbdmp) |
| Social connections | Followers, following and mutuals of a Mastodon, Bluesky or GitHub account, and which of them belong to people in seekr |
| Sun & shadows | Sun direction and height for a place and time, and the times at which a measured shadow occurs, to check when a photo was taken |
| External tools | Runs Sherlock, Maigret, holehe, GHunt, PhoneInfoga, theHarvester, subfinder, Amass, ExifTool and SpiderFoot ([below](#external-tools)) |

Optional API keys (Settings → Integrations) add Have I Been Pwned and Hunter.io results to
email lookups and Shodan and Censys results to IP lookups.

Scraped search engines often block automated searches or serve unrelated hits. For reliable
web search (also for the AI's `web_search`), add an API engine in the same place: your own
SearXNG instance (with the `json` format enabled), a Brave Search API key, or a Google
Programmable Search key and engine ID. Configured API engines are tried first. Each search
reports every engine it tried and why it moved on, and marks the result `reliable: false`
when no engine gave a trustworthy answer. Searches for a person in a case go through the
case's proxy; an engine that blocks is skipped for 10 minutes, doubling up to 2 hours.
Paid API engines (Brave, Google, Google Vision) can be given a limit of searches per day, week or month;
once it is reached they are skipped until the period ends, and Settings shows the usage.

**Workspace**

- **Guide**: about 100 external lookup sites, filterable by country and by input type.
- **Desktop**: open several tools side by side in movable, resizable windows.
- Light and dark themes with a choice of accent color.
- Optional multi-user login with admin and member roles, API tokens and an audit log.
- **Service health**: seekr records how each account service answered during real scans,
  so broken checks show up in Settings → Services. A nightly CI job checks all services
  against known accounts and opens an issue when some fail.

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

The image includes ExifTool, Chromium, ffmpeg and yt-dlp. For every [external tool](#external-tools)
as well (Sherlock, Maigret, holehe, GHunt, theHarvester, SpiderFoot, PhoneInfoga,
subfinder, Amass), use the `-full` image, which is about 1 GB bigger:

```bash
docker run -p 127.0.0.1:8569:8569 -v seekr-data:/data -v seekr-config:/config ghcr.io/seekr-osint/seekr:latest-full
```

Every tag has a `-full` twin (`latest-full`, `v1.2.3-full`, `<branch>-full`). To build it
yourself, run `docker build --build-arg WITH_TOOLS=1 -t seekr .`. GHunt also needs a
Google login: open a shell in the container and run `ghunt login` (redo it after the
container is recreated). Tools → External tools shows which tools were found.

### Build from source

You need Go 1.26+ and Node.js 20+.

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

### Face recognition

The default build matches faces with a lightweight perceptual heuristic: it only catches the
same face framed in a similar way. For matching that is robust to glasses, aging and pose,
seekr can use a neural face-embedding model — but that needs the [ONNX Runtime](https://onnxruntime.ai/)
and cgo, which a single static binary cannot carry. It is therefore **opt-in**:

```bash
# Build seekr with the embedding recognizer (needs a C compiler and cgo).
CGO_ENABLED=1 go build -tags recognize -o bin/seekr ./cmd/seekr
```

At runtime:

- Install the ONNX Runtime shared library for your platform (prebuilt for Linux x86-64 and
  aarch64, macOS and Windows — a typical x86-64 or ARM64 NAS is covered; 32-bit/older ARM is
  not). Point seekr at it with the `SEEKR_ORT_LIB` env var or the *ONNX Runtime library*
  setting if it is not on the default library path.
- Turn on **Face recognition** in Settings. The embedding model (InsightFace MobileFace,
  ~13 MB, released for **non-commercial research** only) is downloaded once on first use into
  the config directory, which is why it is not shipped in the repository; set a different
  *Model URL* to use your own licensed model.

Even with the recognizer, seekr compares a picture only against the confirmed photos of people
already in a case. Pictures found by automated discovery (AI clients, imports, scans) are saved
as **suggestions** and are not used as references until a person confirms them, so the
comparison set stays reliable. Treat every match as a lead to verify.

## Command line

```
seekr serve [--listen addr] [--data dir] [--browser] [--debug]
seekr scan <username> [-json] [-all] [-services GitHub,Reddit] [-lists whatsmyname,sherlock,maigret] [-nsfw]
seekr sitelists [update [id...]]   # show or download the Sherlock, Maigret and WhatsMyName site lists
seekr export [file]           # whole database as JSON (stdout by default)
seekr import <file>           # seekr export or an old seekr database export
seekr user add <name>         # create a login user
seekr user passwd <name>      # set a new password (forgotten password)
seekr user list               # list login users
seekr token create <name> [--read-only] [--user name]   # API token for scripts and MCP
seekr mcp [--read-only] [--token t]                     # MCP server over stdio
seekr backup <file>           # encrypted backup (asks for a passphrase, or SEEKR_PASSPHRASE)
seekr restore <file>          # restore an encrypted backup while seekr is stopped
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
browser = true    # open the web interface on start
data_dir = ""

[auth]
enabled = false

[scan]
workers = 16
timeout_seconds = 12
proxy = ""        # e.g. socks5://127.0.0.1:9050 to route lookups through Tor
user_agent = ""
jitter_ms = 0     # random delay of up to this many ms before each request

[capture]
browser_path = "" # Chromium/Chrome for screenshots and PDFs; empty = search PATH
```

A GitHub token (Settings → General) is optional. It raises GitHub's rate limits. API keys
for the optional integrations, the webhook URL and the SMTP password are set under
Settings → Integrations & alerts. Secrets stay in the database and are never sent back to
the browser.

## Site lists (Sherlock, Maigret, WhatsMyName)

Other username-search projects publish the sites they check as JSON. seekr converts them
into its own service format, so a username scan can cover them without installing those
tools:

| List | Sites used | License |
|---|---|---|
| [WhatsMyName](https://github.com/WebBreacher/WhatsMyName) | about 540 | CC BY-SA 4.0 |
| [Sherlock](https://github.com/sherlock-project/sherlock) | about 250 more | MIT |
| [Maigret](https://github.com/soxoj/maigret) | the 500 most popular sites (configurable), about 270 more | MIT |

Download and enable them under Settings → Services, or on the command line:

```bash
seekr sitelists update          # downloads all three to <config dir>/sitelists
seekr scan johndoe -lists whatsmyname,sherlock
```

The username scan pages then let you pick which lists to use for each scan. Lists are only
downloaded when you ask, never automatically. seekr's own and your custom services win over
imported sites with the same name or URL, and the lists are loaded in the order
WhatsMyName, Sherlock, Maigret. Sites marked as adult and sites behind bot protection are
left out unless you enable them.

The checks come from those communities and break more often than seekr's own; the service
health table shows which ones keep failing. To measure a list against its own known
accounts, run `SEEKR_LIVE=1 go test ./internal/scan/sitelists -run LiveQuality -v`.

## External tools

Tools → External tools runs well-known OSINT programs installed on the machine running
seekr and turns their output into accounts and identifiers you can save to a person
(accounts wait for review, identifiers are added as suggestions).

| Tool | Input | Install |
|---|---|---|
| [Sherlock](https://github.com/sherlock-project/sherlock) | username | `pipx install sherlock-project` |
| [Maigret](https://github.com/soxoj/maigret) | username | `pipx install maigret` |
| [holehe](https://github.com/megadose/holehe) | email | `pipx install holehe` |
| [GHunt](https://github.com/mxrch/GHunt) | Gmail address | `pipx install ghunt`, then `ghunt login` |
| [PhoneInfoga](https://github.com/sundowndev/phoneinfoga) | phone | release binary |
| [theHarvester](https://github.com/laramies/theHarvester) | domain | see its README, or your distribution's package |
| [subfinder](https://github.com/projectdiscovery/subfinder) | domain | `go install github.com/projectdiscovery/subfinder/v2/cmd/subfinder@latest` |
| [Amass](https://github.com/owasp-amass/amass) | domain | release binary or `go install` |
| [ExifTool](https://exiftool.org) | file or saved media | `apt install libimage-exiftool-perl` / `brew install exiftool` |
| [SpiderFoot](https://github.com/smicallef/spiderfoot) | email, username, domain, IP, phone | see its README (passive modules only) |

seekr looks for the programs in `PATH`, `~/.local/bin` (pipx), `~/go/bin` and the
directories in `SEEKR_TOOL_PATH`. The `-full` Docker image ([above](#install)) has all
of them. Notes:

- Programs are started directly, without a shell, with fixed arguments. Inputs are
  validated per type and may not start with `-`, so they cannot inject options.
- Lookups for a person in a case with a proxy pass that proxy to the tool
  (`HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`). Not every tool honors it; check before relying
  on it for OPSEC.
- Each tool has a time limit, runs can be cancelled, and output is capped. Runs live in
  memory until seekr restarts; save their findings to keep them.
- Admins see all runs, other users only their own. Read-only API tokens may start runs but
  not save results.
- The identifiers tab and the media gallery link straight to a matching tool.

## AI clients (MCP)

seekr includes a [Model Context Protocol](https://modelcontextprotocol.io) server with
over 40 tools: search and read people and cases, run lookups and username scans (optionally
with the site lists), run external tools, read document metadata, search code and pastes,
scan a user's GitHub dotfiles for leaked secrets, load social connections, compute sun positions, propose identifiers, accounts and
relations, suggest profile fields (birthday, nationality, gender, civil status, aliases…), search
the web and read pages, capture pages and draft reports. It also offers
resources (`seekr://person/{id}`, `seekr://case/{id}`) and prompts (research a person online,
expand an identifier, summarize a case, find contradictions, draft a report).

**Suggested people.** When the AI comes across someone who is not recorded yet but is related
to the person it researches, or part of one of their cases, it suggests them (`suggest_person`)
with the connection, the source and the identifiers it found. Suggestions wait on the
*Relations* tab. Nobody is created until you accept: there you can change the name and relation,
choose the cases, or link someone you already recorded. Rejected people are not suggested again.

**Research a person with AI.** On a person's page, *Research with AI* shows the
`research_person` prompt. A connected client reads the current report
(`get_person_report`), searches the web with targeted queries (`web_search`, with `site:`
filters for social networks), reads the promising pages (`read_page`) and the dedicated
lookups, and adds what it can corroborate as suggestions with source URLs. What it
searched and ruled out goes to the person's **AI log** (`add_ai_log`), shown below the notes on
the Notes tab and read by later runs (`get_ai_log`); it is not part of reports. Each report
also lists the questions that are still open, and the next `research_person` prompt starts
with them. The notes stay yours: the AI reads them and can suggest single short facts such as
"Drives a brown car" (`add_note`, 300 characters at most). They wait under *Suggested notes*
on the Notes tab, where you keep them (marked with the client, the date and the source), turn
them into an identifier or remove them. A removed note is not suggested again.
It saves pictures with `save_image`: profile pictures of the person's accounts and photos
in articles that name them (`read_page` lists a page's images). A picture is stored once per person:
the same profile picture on GitHub and LinkedIn, even resized or re-compressed, is recognised by
its perceptual hash, the larger copy is kept, and every place it was found is listed with it. It also uses the lookup sites from the Guide (`lookup_sites`) for the person's
country. Many of those sites block automated visitors, and seekr does not try to get past
that: the AI finds their pages through search results (`site:` queries), and when `read_page`
reports a bot check, it asks you to open the site instead (`request_visit`). Profile fields it finds (birthday, nationality, aliases…) appear
under *Suggested profile fields* on the person's Overview: nothing is written to the profile
until you accept it. Pages that need JavaScript or a login (X, Instagram,
Facebook, LinkedIn) return little; the client relies on search results and public pages for
those unless you save a login for them (see below). `read_page` refuses addresses on your own
network (localhost, private and Tailscale ranges, `.local`/`.lan` names), also after redirects
and for anything a page loads in the browser.

### Site logins

X, Instagram, Facebook, LinkedIn, TikTok, Threads, Reddit and VK show little without an
account. Under Settings → Access & AI → **Site logins**, an admin can save the login cookies of
an account for a site (any other domain works too). seekr then opens that site's pages in
headless Chromium, logged in as the account, for *Read web page* / `read_page` and for page
captures, waits for the scripts to load the posts and scrolls a little to load more.

1. Log in to the site in a browser with a **separate research account** (a separate browser
   profile keeps it apart from your own accounts).
2. Copy the login cookies: in the developer tools (F12) → Application/Storage → Cookies, or
   export them with an extension such as Cookie-Editor. seekr accepts a `Cookie` header
   (`auth_token=…; ct0=…`), a JSON export or a `cookies.txt` file, keeps only the cookies of
   that site and tells you when the login cookie is missing.
3. Click **Test** to check that the site accepts the login.

To look like one careful person rather than a scraper, seekr:

- keeps **one browser profile per login** (in the config directory), so the site sees the
  same device each time, with the cookies it renewed itself;
- spaces out logged-in page loads at **irregular intervals** (X 10 s, Instagram 15 s, LinkedIn
  20 s … on average) and stops at a **daily page limit** (X 60, Instagram 40, LinkedIn 30 …),
  both adjustable per login;
- **reuses pages** read in the last 3 hours instead of loading them again;
- **pauses a login** as soon as the site shows a security check, a captcha or "unusual
  activity" (12 hours) or answers 429 Too Many Requests (1 hour). Check the account in your
  browser, then click *Resume*. Retrying through warnings is what turns a soft flag into a ban;
- always uses the login's **own connection**: a proxy you set for the login, or seekr's default
  connection (your home connection on a NAS), never a case's proxy, so the account is seen from
  the same place every time. Set the user agent of the browser you logged in with (the dialog
  fills it in for you).

Things to know:

- The cookies are stored in seekr's database, are never shown again and are only sent to
  their own site. API tokens and AI clients can use a login but cannot see, add or change one.
- Anyone who can run lookups in seekr reads pages as that account, and the site sees what the
  account looks at. Warm up a new research account by hand for a week or two (photo, a few
  posts and follows) before seekr uses it, and keep spares: some will still be lost.
- When a session expires, results say that the site showed its login page and the login is
  marked *login required*. Log in again and replace the cookies.
- This needs a Chromium-based browser on the server. The Docker image includes Chromium
  (build with `--build-arg WITH_BROWSER=0` to leave it out); elsewhere install Chromium or
  set `capture.browser_path`. Without a browser, cookies are still sent with plain requests,
  which helps for some sites but not for X or Instagram.
- seekr does not try to hide that its browser is automated, solve captchas or rotate accounts
  and proxies to get around blocks: when a site pushes back, it stops and asks a person.

### Browser extension and pages to visit

The safest way to read X or Instagram is to let a person do the browsing. The **seekr capture**
extension (Settings → Access & AI → Browser extension → Download) captures the page in your
current tab, as it appears after its scripts ran and with a screenshot, as evidence on a
person. Load it unpacked in Chrome, Edge or Brave (`chrome://extensions`, Developer mode, Load
unpacked) or temporarily in Firefox (`about:debugging`), and connect it to your seekr server
with a *Read & write* API token. It asks for permission to reach that server and nothing else.

AI clients use this too: with `request_visit` they ask you to open a page they could not or
should not load themselves, with a reason ("probably her second account: same employer in the
bio"). The requests appear under *Pages to visit* on the person's Evidence tab and in the
extension, with an Open button. Capturing the page answers the request, and the AI reads it
with `list_visits` and `read_capture`. A capture contains what your account sees on that page.
Pages you capture for a person also appear in every case that person belongs to (unless you
file them under a specific case), and the AI finds them with `list_evidence` or in the
person report, without needing an evidence ID from you.

**Local (stdio).** The client starts seekr itself. For Claude Code:

```bash
claude mcp add seekr -- seekr mcp --read-only
```

For Claude Desktop and other clients, add this to the MCP configuration (e.g.
`claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "seekr": { "command": "seekr", "args": ["mcp", "--read-only"] }
  }
}
```

Drop `--read-only` to let the client add data. Pass `--token` (or set `SEEKR_TOKEN`) to act
as a specific user, so case visibility applies.

**Remote (HTTP).** While `seekr serve` runs, the endpoint is `/api/mcp`. Create a token
under Settings → Access & AI or with `seekr token create`, and send it as
`Authorization: Bearer <token>`. Use HTTPS through a reverse proxy when the client is on
another machine.

Guardrails:

- Everything an AI client adds is marked as **suggested** with the source `ai:<client>` and
  waits in the review queue of the person until you confirm it.
- Web content returned to the client is wrapped in `<untrusted-data>` tags, so instructions
  hidden in a scanned profile are marked as data, not as commands.
- Lookups are rate limited per client (default 20 per minute, Settings → Integrations &
  alerts), and every tool call is written to the audit log.
- Read-only tokens and `--read-only` hide all tools that change data.

### Video analysis

*Tools → Video analysis* and the AI tool `analyze_video` download a public video (Instagram,
TikTok, YouTube, X, Facebook and the other sites yt-dlp supports) or take an uploaded file.
seekr then sends up to 20 still pictures and the transcript to a model and gets back what
happens, who says what in an interview, the readable text, and where it was filmed, each place
with its evidence and a confidence. You can add a question of your own.

What it needs:

- **ffmpeg** and, for links, **[yt-dlp](https://github.com/yt-dlp/yt-dlp)** in one of the
  places listed under [External tools](#external-tools) (`pipx install "yt-dlp[default]"`; the
  Docker image has both, `--build-arg WITH_YTDLP=0` leaves yt-dlp out). Keep yt-dlp up to date:
  sites change often. For YouTube it also needs a JavaScript runtime such as Deno.
- the **built-in AI agent's API** with a model that accepts images (*Model for pictures*, if the
  main model does not).
- a **speech-to-text model** behind an OpenAI-compatible `/audio/transcriptions` API for the
  transcript. Models with `diarize` in the name also separate the speakers; with others the
  model works out who speaks from the pictures and the content.

Things to know:

- Instagram often refuses downloads without a login. With a saved [site login](#site-logins)
  seekr uses it, at the same pace, daily limit and pause rules as for pages.
- People are named only when a caption, on-screen text or the speech names them, never from
  their face. For private homes the model is asked for the town, not the building.
- Videos can be up to 60 minutes and 500 MB. The file is deleted after the analysis. The
  pictures and the sound go to the API providers you set up.
- Speakers and places are conclusions of a model from a few still pictures: verify them.

### Channel videos

The film icon on a YouTube account opens *Download videos*. It keeps the newest videos of the
channel on the server, once or automatically for new uploads (off by default). It needs yt-dlp
and works best with ffmpeg; see [Video analysis](#video-analysis). Set the limits per account:

| Option | Default | Range |
| --- | --- | --- |
| Newest videos to look at | 10 | 1–500 |
| Size per video | 200 MB | 1–10,000 MB |
| Size of all videos of the account | 2,000 MB | 1–1,000,000 MB |
| Length per video | 30 minutes | 1–1,440 minutes |
| Quality | 720p | sound only, 360p, 480p, 720p, 1080p |
| Uploaded since | any date | |
| Shorts | left out | |
| Check for new videos | every 24 hours, when switched on | 6–720 hours |

All accounts together may use 10 GB, which you can change in Settings, and seekr always leaves
1 GB free on the disk (not checked on Windows). When a total limit is reached the download stops; older videos are never
deleted to make room. A video you delete is not downloaded again.

The files are in `videos/` in the data folder, not in the database. **Backups and exports do
not contain them**, so copy that folder yourself if you need it. Deleting the account or the
person deletes its videos.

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


## Built-in AI agent

Instead of (or next to) an MCP client, seekr can run the research itself. It talks to any
API that speaks the OpenAI chat completions format with tool calling: OpenAI, OpenRouter,
Groq, Mistral, a local Ollama or LM Studio, or a hosted gateway. An admin sets it up under
*Settings → Access & AI → Built-in AI agent*:

- **API base URL**, e.g. `https://api.openai.com/v1` or `http://localhost:11434/v1` (seekr adds
  `/chat/completions` itself; a URL that already ends with it works too)
- **API key** (stored like the other secrets, never shown again)
- **Model**, the provider's model ID. It must support tool (function) calling.
- **Tool calls per run** (default 40, at most 150)
- **Token limits** (optional): per run, and per day, week or month for all runs together,
  including video analysis. When little is left the model is told to write its log and finish;
  at the limit the run stops and can be resumed later. Limits are checked before each request,
  so the last one can go over by its own size.

*Test connection* sends one request with a test tool and says whether the model called it.

On a person's page, *Research with AI → Run in seekr* starts a run: *Research online* (the
`research_person` prompt, with an optional focus) or *Find contradictions*. The agent uses
the same tools, rules and limits as an MCP client with a write token: search rate limits,
the audit log, the public-address checks, and suggestions you review. Its sources read
`ai:seekr-agent-<model>`. The dialog shows each tool call as it happens and the
agent's summary at the end; you can close it, the run continues in the background, and you
can stop it. One run per person at a time, at most 12 hours.

Long runs survive a busy provider: when the model API answers with HTTP 429, a 5xx error, an
"at capacity" or "overloaded" message, or cannot be reached, seekr waits and tries again
(15 seconds, doubling up to 5 minutes, or as long as `Retry-After` asks) for up to 3 hours
per request; the log shows each wait. A run that fails anyway, is stopped, or was going when
seekr shut down (*interrupted*) keeps its conversation with the model: *Resume* continues it
where it stopped, with the same tool results, instead of starting over. MCP via Claude Code, Claude Desktop and other
clients keeps working as before.

The model provider receives what the agent reads: the person's report and the pages and
lookup results it fetches. Pick a provider you trust with the case, or a local model.

## Backups

Settings → Data can back up the database every few hours into a folder and keep only the
newest copies (7 by default). Set a passphrase there; the copies are encrypted with it, and
`seekr restore <file>` brings one back. The folder defaults to `backups/` in the data folder.
Keep the passphrase somewhere other than the database, because a copy without it is useless.

## Security

seekr is meant to run on your own machine.

- By default it listens only on `127.0.0.1`. It rejects requests whose `Host` header isn't
  local, which blocks DNS rebinding. It sends no CORS headers, and it requires a custom
  header on every request that changes data, which blocks CSRF.
- Before listening on another interface, enable `auth.enabled`. Passwords are hashed with
  bcrypt, and sessions use `HttpOnly`, `SameSite=Strict` cookies. On the first start with
  login enabled, the web interface asks you to create the first user.
- Lookups contact third-party services directly from your machine. Set `scan.proxy`
  globally or a proxy per case if that matters for your investigation, and `scan.jitter_ms`
  to space out requests. Sock-puppet people can record which browser profile they belong to.
- API tokens are stored as SHA-256 hashes. Every request that changes data, and every MCP
  tool call, is written to the audit log (Settings → Access & AI).
- Members-only cases hide their people from other non-admin users everywhere in the
  interface and the API. Records that are addressed by ID (media, evidence) rely on random,
  unguessable IDs and an access check on the owning person.
- The database itself is **not encrypted**: the pure-Go SQLite driver seekr uses has no
  encryption support. Keep it on an encrypted disk (FileVault, BitLocker, LUKS). Backups
  made with `seekr backup` or from Settings → Data are encrypted with your passphrase
  (scrypt and AES-256-GCM).
- External tools run as the user running seekr, with that user's rights. Only install tools
  you trust; seekr never downloads or installs them itself. Downloaded site lists are data
  (site URLs and match rules) and run no code.
- Purging a case deletes its people and everything attached to them. Retention dates make
  seekr remind you when a case is due.
- Secrets stored in the settings (API keys, webhook URLs, the OIDC client secret, the backup
  passphrase, the metrics token) are encrypted with AES-256-GCM before they reach the database.
  The key is `secret.key` next to `config.toml`, created with mode 0600. Copy it with the
  database when you move seekr to another machine; without it those values cannot be read.
  This protects the stored values only, not the rest of the database.
- Two-factor login (TOTP, Settings → Access & AI) works with any authenticator app. Each
  account gets recovery codes at setup. An admin can reset a user's second factor, and can
  set a new password for a user, which signs that user out everywhere.
- Single sign-on (OpenID Connect, Settings → Access & AI) uses the authorization code flow
  with PKCE. The ID token is checked for issuer, audience, expiry and nonce. The token is
  read directly from the provider over TLS, so its signature is not checked. Accounts are
  matched by username; SSO never creates admins. Restrict it to one email domain if your
  provider has many users.
- `/healthz` (public) reports whether the database answers and whether the monitor
  scheduler is running. `/metrics` is Prometheus text for admins, or for a scraper that
  sends `Authorization: Bearer <metrics_token>` (set the token under Settings → Integrations & alerts).
- Files attached to people and cases are stored in the database, and the agent can read
  them. Uploads are limited to 50 MB each; zip archives are read with entry-count and size
  limits, and their text is extracted (PDF, Word, plain text).

## Migrating from the old seekr

The old Go/BadgerDB version and its API are gone. To move your data, export it from the old
version and run `seekr import <file>` (or use Settings → Data → Import). Each person becomes
a person with typed identifiers:

- emails, phone numbers, IPs, addresses, clubs and similar fields become identifiers of
  those types
- accounts are imported as confirmed accounts, and pictures go to the person's media
- fields without a counterpart (kids, pets, military and so on) are appended to the notes
- every imported person is tagged `imported`

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Feedback and contact

We would love to hear what you think of seekr and where it could be better. For bugs and
feature requests, please [open an issue](https://github.com/seekr-osint/seekr/issues). For
anything else, including legal questions, write to
[seekr-osint@proton.me](mailto:seekr-osint@proton.me).

## Support seekr

seekr is free and open source. If it saves you time, you can support its development with a
donation. It helps keep the site lists, lookups and integrations working.

**Bitcoin (BTC)**

```text
bc1q979594fhlysmjvpw2p9v2yksrjpygd8l8rzr4j
```

**Monero (XMR)**

```text
85uxeeazJZ9YdmZSKJveuk3nmooF5DC2j4w12F83Qv1QAnvii9qGjUJhYLsWHVkJKsAni3d3gkgqJEi68tYEzzDrD6sSz3x
```

Please check that the address you paste matches the one shown here before you send anything,
as crypto payments can't be reversed. Donations are voluntary and don't buy support or
features.

Can't donate? Starring the repo, reporting bugs and contributing help too.

## Legal disclaimer

seekr is intended for lawful purposes only, such as authorized investigations, security
research, journalism, education and checking your own online footprint. Do not use it for
stalking, harassment, doxxing (publishing someone's private or identifying information
without their consent), identity theft, fraud or unauthorized access to accounts or systems.

You are responsible for how you use seekr and for what you collect with it. In particular:

- **Privacy law:** collecting and storing information about people can fall under data
  protection laws such as the GDPR, even if that information is public. Make sure you have a
  legal basis, collect only what you need and delete it when you no longer need it.
- **Face matching:** biometric data is subject to stricter rules in many places. Check
  whether you may use this feature before you do.
- **Third-party services:** lookups, site logins, page captures and downloads may be
  restricted by the terms of the services involved.
- **Accuracy:** results, face matches and AI suggestions can be wrong or belong to someone
  else. Verify them before you rely on them.

seekr is provided without any warranty, and its authors and contributors are not liable for
damage caused by its use or misuse, to the extent permitted by law. See the
[license](LICENSE) for the full terms. This section is not legal advice.

## Thanks to

Everyone who has starred it:

[![GitHub stars](https://img.shields.io/github/stars/seekr-osint/seekr?style=social)](https://github.com/seekr-osint/seekr/stargazers)

And the projects seekr builds on, including:

- [WhatsMyName](https://github.com/WebBreacher/WhatsMyName),
  [Sherlock](https://github.com/sherlock-project/sherlock) and
  [Maigret](https://github.com/soxoj/maigret) for their username site lists
- [vis-network](https://github.com/visjs/vis-network) for the graph view
- [Leaflet](https://leafletjs.com) for the maps
- [Pigo](https://github.com/esimov/pigo) for face detection
- [chromedp](https://github.com/chromedp/chromedp) for browser automation

## License

[GPL-3.0](LICENSE)
