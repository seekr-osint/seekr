# Contributing

Please note we have a code of conduct, please follow it in all your interactions with the project.

## Development setup

You need Go 1.25+ and Node.js 20+.

```bash
make dev                      # API server on 127.0.0.1:8569
cd web && npm install && npm run dev   # frontend with hot reload on :5173
```

Layout:

- `cmd/seekr`: the CLI and server entry point
- `internal/store`: SQLite storage and migrations. Never edit an existing migration;
  add a new one.
- `internal/scan`: lookups (accounts, email, phone, IP/domain, other tools)
- `internal/server`: HTTP API
- `web/`: React + TypeScript frontend, embedded into the binary from `web/dist`

## Adding an account service

Most services need no Go code. Add an entry to `internal/scan/accounts/services.json`, with
a `test` username that exists. The README explains the format. Then check it with:

```bash
go test -tags live -run TestLive ./internal/scan/accounts/
```

## Pull Request Process

1. Run `make test` before opening a pull request. Add tests for new behaviour where you can.
2. Keep pull requests focused, and describe what you changed and how you tested it.
3. Update the README when you change the CLI, the configuration or the service format.
4. A maintainer reviews and merges the pull request.

## Code of Conduct

### Our Pledge

In the interest of fostering an open and welcoming environment, we as
contributors and maintainers pledge to making participation in our project and
our community a harassment-free experience for everyone, regardless of age, body
size, disability, ethnicity, gender identity and expression, level of experience,
nationality, personal appearance, race, or sexual identity and
orientation.

### Our Standards

Examples of behavior that contributes to creating a positive environment include:

* Using welcoming and inclusive language
* Being respectful of differing viewpoints and experiences
* Gracefully accepting constructive criticism
* Focusing on what is best for the community
* Showing empathy towards other community members

Examples of unacceptable behavior by participants include:

* The use of sexualized language or imagery and unwelcome sexual attention or
advances
* Trolling, insulting/derogatory comments, and personal or political attacks
* Public or private harassment
* Publishing others' private information, such as a physical or electronic
  address, without explicit permission
* Other conduct which could reasonably be considered inappropriate in a
  professional setting

### Our Responsibilities

Project maintainers are responsible for clarifying the standards of acceptable
behavior and are expected to take appropriate and fair corrective action in
response to any instances of unacceptable behavior.

Project maintainers have the right and responsibility to remove, edit, or
reject comments, commits, code, wiki edits, issues, and other contributions
that are not aligned to this Code of Conduct, or to ban temporarily or
permanently any contributor for other behaviors that they deem inappropriate,
threatening, offensive, or harmful.

### Scope

This Code of Conduct applies both within project spaces and in public spaces
when an individual is representing the project or its community. Examples of
representing a project or community include using an official project e-mail
address, posting via an official social media account, or acting as an appointed
representative at an online or offline event. Representation of a project may be
further defined and clarified by project maintainers.

### Attribution

This Code of Conduct is adapted from the [Contributor Covenant][homepage], version 1.4,
available at [http://contributor-covenant.org/version/1/4][version]

[homepage]: http://contributor-covenant.org
[version]: http://contributor-covenant.org/version/1/4/
