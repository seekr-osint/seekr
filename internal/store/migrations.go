package store

import (
	"context"
	"database/sql"
)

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
	// v2: review status for identifiers, roles, API tokens, audit log,
	// service health, monitoring, cases and evidence, media metadata.
	`
ALTER TABLE items ADD COLUMN status TEXT NOT NULL DEFAULT 'confirmed';
ALTER TABLE people ADD COLUMN browser_profile TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'admin';
ALTER TABLE media ADD COLUMN meta TEXT NOT NULL DEFAULT '{}';
ALTER TABLE media ADD COLUMN phash TEXT NOT NULL DEFAULT '';

CREATE TABLE api_tokens (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL,
	token_hash   TEXT NOT NULL UNIQUE,
	prefix       TEXT NOT NULL,
	scope        TEXT NOT NULL DEFAULT 'read',
	user_id      TEXT REFERENCES users(id) ON DELETE CASCADE,
	created_at   TEXT NOT NULL,
	last_used_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE audit_log (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	at        TEXT NOT NULL,
	actor     TEXT NOT NULL DEFAULT '',
	via       TEXT NOT NULL DEFAULT 'web',
	action    TEXT NOT NULL,
	target    TEXT NOT NULL DEFAULT '',
	status    INTEGER NOT NULL DEFAULT 0,
	detail    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX audit_at ON audit_log(at);

CREATE TABLE service_health (
	service        TEXT PRIMARY KEY,
	last_status    TEXT NOT NULL DEFAULT '',
	last_error     TEXT NOT NULL DEFAULT '',
	last_checked   TEXT NOT NULL DEFAULT '',
	last_ok        TEXT NOT NULL DEFAULT '',
	error_streak   INTEGER NOT NULL DEFAULT 0,
	checks         INTEGER NOT NULL DEFAULT 0,
	errors         INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE monitors (
	id             TEXT PRIMARY KEY,
	person_id      TEXT REFERENCES people(id) ON DELETE CASCADE,
	kind           TEXT NOT NULL,
	target         TEXT NOT NULL,
	label          TEXT NOT NULL DEFAULT '',
	interval_hours INTEGER NOT NULL DEFAULT 24,
	enabled        INTEGER NOT NULL DEFAULT 1,
	state          TEXT NOT NULL DEFAULT '{}',
	last_run       TEXT NOT NULL DEFAULT '',
	last_error     TEXT NOT NULL DEFAULT '',
	created_at     TEXT NOT NULL
);

CREATE TABLE alerts (
	id         TEXT PRIMARY KEY,
	monitor_id TEXT REFERENCES monitors(id) ON DELETE SET NULL,
	person_id  TEXT REFERENCES people(id) ON DELETE CASCADE,
	title      TEXT NOT NULL,
	detail     TEXT NOT NULL DEFAULT '',
	url        TEXT NOT NULL DEFAULT '',
	read       INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);
CREATE INDEX alerts_created ON alerts(created_at);

CREATE TABLE cases (
	id              TEXT PRIMARY KEY,
	name            TEXT NOT NULL,
	status          TEXT NOT NULL DEFAULT 'open',
	description     TEXT NOT NULL DEFAULT '',
	purpose         TEXT NOT NULL DEFAULT '',
	legal_basis     TEXT NOT NULL DEFAULT '',
	visibility      TEXT NOT NULL DEFAULT 'everyone',
	proxy           TEXT NOT NULL DEFAULT '',
	retention_until TEXT NOT NULL DEFAULT '',
	created_by      TEXT NOT NULL DEFAULT '',
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL
);

CREATE TABLE case_people (
	case_id   TEXT NOT NULL REFERENCES cases(id) ON DELETE CASCADE,
	person_id TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	added_at  TEXT NOT NULL,
	PRIMARY KEY (case_id, person_id)
);
CREATE INDEX case_people_person ON case_people(person_id);

CREATE TABLE case_members (
	case_id TEXT NOT NULL REFERENCES cases(id) ON DELETE CASCADE,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	role    TEXT NOT NULL DEFAULT 'editor',
	PRIMARY KEY (case_id, user_id)
);

CREATE TABLE case_events (
	id         TEXT PRIMARY KEY,
	case_id    TEXT NOT NULL REFERENCES cases(id) ON DELETE CASCADE,
	person_id  TEXT REFERENCES people(id) ON DELETE SET NULL,
	date       TEXT NOT NULL,
	title      TEXT NOT NULL,
	detail     TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

CREATE TABLE evidence (
	id          TEXT PRIMARY KEY,
	case_id     TEXT REFERENCES cases(id) ON DELETE CASCADE,
	person_id   TEXT REFERENCES people(id) ON DELETE SET NULL,
	url         TEXT NOT NULL,
	final_url   TEXT NOT NULL DEFAULT '',
	title       TEXT NOT NULL DEFAULT '',
	note        TEXT NOT NULL DEFAULT '',
	status_code INTEGER NOT NULL DEFAULT 0,
	headers     TEXT NOT NULL DEFAULT '{}',
	html        BLOB,
	html_sha256 TEXT NOT NULL DEFAULT '',
	screenshot  BLOB,
	screenshot_sha256 TEXT NOT NULL DEFAULT '',
	captured_by TEXT NOT NULL DEFAULT '',
	captured_at TEXT NOT NULL
);
CREATE INDEX evidence_case ON evidence(case_id);
CREATE INDEX evidence_person ON evidence(person_id);
`,
	// v3: pages the AI asks the investigator to open in their own browser.
	`
CREATE TABLE visit_requests (
	id           TEXT PRIMARY KEY,
	person_id    TEXT REFERENCES people(id) ON DELETE CASCADE,
	case_id      TEXT REFERENCES cases(id) ON DELETE CASCADE,
	url          TEXT NOT NULL,
	reason       TEXT NOT NULL DEFAULT '',
	requested_by TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL DEFAULT 'pending',
	evidence_id  TEXT REFERENCES evidence(id) ON DELETE SET NULL,
	created_at   TEXT NOT NULL,
	done_at      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX visit_requests_status ON visit_requests(status);
CREATE INDEX visit_requests_person ON visit_requests(person_id);
`,
	// v4: values for profile fields (birthday, nationality…) proposed by AI
	// clients or colleagues, waiting for review.
	`
CREATE TABLE profile_suggestions (
	id          TEXT PRIMARY KEY,
	person_id   TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	field       TEXT NOT NULL,
	value       TEXT NOT NULL,
	reason      TEXT NOT NULL DEFAULT '',
	confidence  INTEGER NOT NULL DEFAULT 0,
	source      TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL DEFAULT 'pending',
	created_at  TEXT NOT NULL,
	decided_by  TEXT NOT NULL DEFAULT '',
	decided_at  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX profile_suggestions_person ON profile_suggestions(person_id, status);
`,
	// v5: research runs of the built-in AI agent (an OpenAI-compatible model).
	`
CREATE TABLE agent_runs (
	id          TEXT PRIMARY KEY,
	person_id   TEXT REFERENCES people(id) ON DELETE CASCADE,
	prompt      TEXT NOT NULL,
	focus       TEXT NOT NULL DEFAULT '',
	model       TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL DEFAULT 'running',
	started_by  TEXT NOT NULL DEFAULT '',
	steps       INTEGER NOT NULL DEFAULT 0,
	tokens_in   INTEGER NOT NULL DEFAULT 0,
	tokens_out  INTEGER NOT NULL DEFAULT 0,
	summary     TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	log         TEXT NOT NULL DEFAULT '[]',
	created_at  TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX agent_runs_person ON agent_runs(person_id, created_at);
`,
	// v6: the conversation of an agent run, so a failed or interrupted run can be resumed.
	`ALTER TABLE agent_runs ADD COLUMN messages TEXT NOT NULL DEFAULT '';`,
	// v7: reports of AI clients, which used to be appended to the notes.
	// moveAINotes moves the existing ones.
	`
CREATE TABLE ai_log (
	id         TEXT PRIMARY KEY,
	person_id  TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	source     TEXT NOT NULL DEFAULT '',
	text       TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX ai_log_person ON ai_log(person_id, created_at);
`,
	// v8: open questions of AI reports, notes suggested by AI clients, and
	// the history of the notes (starting with the current ones).
	`
ALTER TABLE ai_log ADD COLUMN open_questions TEXT;
CREATE TABLE note_suggestions (
	id         TEXT PRIMARY KEY,
	person_id  TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	text       TEXT NOT NULL,
	source_url TEXT NOT NULL DEFAULT '',
	source     TEXT NOT NULL DEFAULT '',
	status     TEXT NOT NULL DEFAULT 'pending',
	created_at TEXT NOT NULL,
	decided_by TEXT NOT NULL DEFAULT '',
	decided_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX note_suggestions_person ON note_suggestions(person_id, status);
CREATE TABLE note_versions (
	id         TEXT PRIMARY KEY,
	person_id  TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	notes      TEXT NOT NULL,
	author     TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX note_versions_person ON note_versions(person_id);
INSERT INTO note_versions (id, person_id, notes, created_at)
	SELECT lower(hex(randomblob(10))), id, notes, updated_at FROM people WHERE notes <> '';
`,
	// v9: per-image face descriptors, used to match a picture against the
	// people already in a case. NULL means the image has not been scanned for
	// faces yet; '[]' means it was scanned and none were found.
	`ALTER TABLE media ADD COLUMN faces TEXT;`,
	// v10: review status of an image. 'confirmed' images are trusted as face
	// references; 'pending' images (added by automated discovery) wait for a
	// person to confirm them before they are used as references.
	`ALTER TABLE media ADD COLUMN review TEXT NOT NULL DEFAULT 'confirmed';`,
	// v11: files (any type) attached to a person or a case, with the text
	// extracted from them for the AI.
	`
CREATE TABLE files (
	id          TEXT PRIMARY KEY,
	person_id   TEXT REFERENCES people(id) ON DELETE CASCADE,
	case_id     TEXT REFERENCES cases(id) ON DELETE CASCADE,
	name        TEXT NOT NULL,
	mime        TEXT NOT NULL DEFAULT '',
	kind        TEXT NOT NULL DEFAULT '',
	size        INTEGER NOT NULL DEFAULT 0,
	sha256      TEXT NOT NULL DEFAULT '',
	caption     TEXT NOT NULL DEFAULT '',
	text        TEXT NOT NULL DEFAULT '',
	data        BLOB NOT NULL,
	uploaded_by TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	CHECK ((person_id IS NULL) <> (case_id IS NULL))
);
CREATE INDEX files_person ON files(person_id, created_at);
CREATE INDEX files_case ON files(case_id, created_at);
`,
	// v12: two-factor login (TOTP). The secret is sealed like other
	// credentials; totp_recovery holds the hashes of unused recovery codes.
	`
ALTER TABLE users ADD COLUMN totp_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN totp_recovery TEXT NOT NULL DEFAULT '[]';
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;
`,
	// v13: who a case is assigned to, and the tasks of a case.
	`
ALTER TABLE cases ADD COLUMN assignee_id TEXT NOT NULL DEFAULT '';
CREATE TABLE case_tasks (
	id          TEXT PRIMARY KEY,
	case_id     TEXT NOT NULL REFERENCES cases(id) ON DELETE CASCADE,
	title       TEXT NOT NULL,
	assignee_id TEXT NOT NULL DEFAULT '',
	due         TEXT NOT NULL DEFAULT '',
	done        INTEGER NOT NULL DEFAULT 0,
	done_at     TEXT NOT NULL DEFAULT '',
	created_by  TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL
);
CREATE INDEX case_tasks_case ON case_tasks(case_id, done, created_at);
`,
	// v14: the profile pictures themselves, not only their addresses, and the
	// videos downloaded from channels. Video files are kept outside the
	// database; triggers queue the files of deleted rows (also of those
	// deleted with their account or person) so the server can remove them.
	`
CREATE TABLE account_avatars (
	id         TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	sha256     TEXT NOT NULL,
	mime       TEXT NOT NULL,
	data       BLOB NOT NULL,
	created_at TEXT NOT NULL,
	UNIQUE(account_id, sha256)
);
ALTER TABLE account_snapshots ADD COLUMN avatar_id TEXT NOT NULL DEFAULT '';
CREATE TABLE channel_jobs (
	account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
	options    TEXT NOT NULL DEFAULT '{}',
	auto       INTEGER NOT NULL DEFAULT 0,
	last_run   TEXT NOT NULL DEFAULT '',
	last_note  TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE channel_videos (
	id         TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	video_id   TEXT NOT NULL,
	title      TEXT NOT NULL DEFAULT '',
	url        TEXT NOT NULL DEFAULT '',
	seconds    REAL NOT NULL DEFAULT 0,
	uploaded   TEXT NOT NULL DEFAULT '',
	status     TEXT NOT NULL,
	note       TEXT NOT NULL DEFAULT '',
	file       TEXT NOT NULL DEFAULT '',
	size       INTEGER NOT NULL DEFAULT 0,
	sha256     TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	UNIQUE(account_id, video_id)
);
CREATE TABLE deleted_video_files (file TEXT PRIMARY KEY);
CREATE TRIGGER channel_videos_deleted AFTER DELETE ON channel_videos WHEN OLD.file <> ''
BEGIN
	INSERT OR IGNORE INTO deleted_video_files (file) VALUES (OLD.file);
END;
CREATE TRIGGER channel_videos_cleared AFTER UPDATE OF file ON channel_videos WHEN OLD.file <> '' AND NEW.file <> OLD.file
BEGIN
	INSERT OR IGNORE INTO deleted_video_files (file) VALUES (OLD.file);
END;
`,
	// v15: new people an AI client suggests while researching a person.
	`
CREATE TABLE person_suggestions (
	id          TEXT PRIMARY KEY,
	person_id   TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	name        TEXT NOT NULL,
	summary     TEXT NOT NULL DEFAULT '',
	relation    TEXT NOT NULL DEFAULT '',
	case_id     TEXT NOT NULL DEFAULT '',
	identifiers TEXT NOT NULL DEFAULT '[]',
	reason      TEXT NOT NULL DEFAULT '',
	source_url  TEXT NOT NULL DEFAULT '',
	confidence  INTEGER NOT NULL DEFAULT 0,
	source      TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL DEFAULT 'pending',
	created_at  TEXT NOT NULL,
	decided_by  TEXT NOT NULL DEFAULT '',
	decided_at  TEXT NOT NULL DEFAULT '',
	created_id  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX person_suggestions_person ON person_suggestions(person_id, status);
`,
}

// dataMigrations run after the SQL of the migration with the same version,
// in the same transaction.
var dataMigrations = map[int]func(*Store, context.Context, *sql.Tx) error{
	7: (*Store).moveAINotes,
}
