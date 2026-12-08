package store

// migrations are applied in order; the index+1 is stored in PRAGMA
// user_version. Never edit a released migration, append a new one instead.
var migrations = []string{
	// v1: initial schema
	`
CREATE TABLE people (
	id           TEXT PRIMARY KEY,
	kind         TEXT NOT NULL DEFAULT 'target',
	name         TEXT NOT NULL,
	aliases      TEXT NOT NULL DEFAULT '[]',
	gender       TEXT NOT NULL DEFAULT '',
	birthday     TEXT NOT NULL DEFAULT '',
	nationality  TEXT NOT NULL DEFAULT '',
	ethnicity    TEXT NOT NULL DEFAULT '',
	civil_status TEXT NOT NULL DEFAULT '',
	religion     TEXT NOT NULL DEFAULT '',
	summary      TEXT NOT NULL DEFAULT '',
	notes        TEXT NOT NULL DEFAULT '',
	tags         TEXT NOT NULL DEFAULT '[]',
	avatar_id    TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL
);

CREATE TABLE items (
	id         TEXT PRIMARY KEY,
	person_id  TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	kind       TEXT NOT NULL,
	value      TEXT NOT NULL,
	label      TEXT NOT NULL DEFAULT '',
	start_date TEXT NOT NULL DEFAULT '',
	end_date   TEXT NOT NULL DEFAULT '',
	source     TEXT NOT NULL DEFAULT '',
	confidence INTEGER NOT NULL DEFAULT 0,
	data       TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX items_person ON items(person_id);
CREATE INDEX items_kind_value ON items(kind, value COLLATE NOCASE);

CREATE TABLE accounts (
	id           TEXT PRIMARY KEY,
	person_id    TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	service      TEXT NOT NULL,
	username     TEXT NOT NULL,
	url          TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL DEFAULT 'found',
	display_name TEXT NOT NULL DEFAULT '',
	bio          TEXT NOT NULL DEFAULT '',
	avatar_url   TEXT NOT NULL DEFAULT '',
	data         TEXT NOT NULL DEFAULT '{}',
	created_at   TEXT NOT NULL,
	checked_at   TEXT NOT NULL,
	UNIQUE(person_id, service, username)
);
CREATE INDEX accounts_person ON accounts(person_id);

CREATE TABLE account_snapshots (
	id           TEXT PRIMARY KEY,
	account_id   TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	display_name TEXT NOT NULL DEFAULT '',
	bio          TEXT NOT NULL DEFAULT '',
	avatar_url   TEXT NOT NULL DEFAULT '',
	data         TEXT NOT NULL DEFAULT '{}',
	taken_at     TEXT NOT NULL
);
CREATE INDEX snapshots_account ON account_snapshots(account_id);

CREATE TABLE relations (
	id         TEXT PRIMARY KEY,
	person_id  TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	other_id   TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	type       TEXT NOT NULL,
	note       TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	CHECK (person_id <> other_id)
);
CREATE INDEX relations_person ON relations(person_id);
CREATE INDEX relations_other ON relations(other_id);

CREATE TABLE organizations (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL,
	kind        TEXT NOT NULL DEFAULT '',
	website     TEXT NOT NULL DEFAULT '',
	location    TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	notes       TEXT NOT NULL DEFAULT '',
	tags        TEXT NOT NULL DEFAULT '[]',
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);

CREATE TABLE memberships (
	id         TEXT PRIMARY KEY,
	org_id     TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
	person_id  TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	role       TEXT NOT NULL DEFAULT '',
	start_date TEXT NOT NULL DEFAULT '',
	end_date   TEXT NOT NULL DEFAULT '',
	note       TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX memberships_org ON memberships(org_id);
CREATE INDEX memberships_person ON memberships(person_id);

CREATE TABLE media (
	id         TEXT PRIMARY KEY,
	person_id  TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	mime       TEXT NOT NULL,
	data       BLOB NOT NULL,
	sha256     TEXT NOT NULL,
	caption    TEXT NOT NULL DEFAULT '',
	source     TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX media_person ON media(person_id);

CREATE TABLE users (
	id            TEXT PRIMARY KEY,
	username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
	password_hash TEXT NOT NULL,
	created_at    TEXT NOT NULL
);

CREATE TABLE sessions (
	token      TEXT PRIMARY KEY,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at TEXT NOT NULL
);

CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`,
}
