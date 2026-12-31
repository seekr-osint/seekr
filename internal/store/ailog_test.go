package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

const oldNotes = "Created by AI client claude.\n\nMy own note.\n\n[2026-12-19, ai:claude] Searched X.\n\nRuled out Y.\n\n" +
	"[2026-12-20, ai:seekr-agent-m] Second run.\n\nMerged from Bob:\nBob's note [2020-01-01, ai: no marker]"

func checkSplit(t *testing.T, s *Store, id string) {
	t.Helper()
	ctx := context.Background()
	p, err := s.GetPerson(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if want := "My own note.\n\nMerged from Bob:\nBob's note [2020-01-01, ai: no marker]"; p.Notes != want {
		t.Errorf("notes: %q", p.Notes)
	}
	log, _ := s.ListAILog(ctx, id)
	if len(log) != 3 {
		t.Fatalf("log: %+v", log)
	}
	by := map[string]AILogEntry{}
	for _, e := range log {
		by[e.Text] = e
	}
	if e := by["Searched X.\n\nRuled out Y."]; e.Source != "ai:claude" || e.CreatedAt != "2026-12-19" {
		t.Errorf("first report: %+v", e)
	}
	if e := by["Second run."]; e.Source != "ai:seekr-agent-m" || e.CreatedAt != "2026-12-20" {
		t.Errorf("second report: %+v", e)
	}
}

func TestMigrationMovesAINotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ai, human := Person{Name: "A", Notes: oldNotes}, Person{Name: "B", Notes: "  Only mine, ai: not a marker.\n"}
	s.CreatePerson(ctx, &ai)
	s.CreatePerson(ctx, &human)
	// Back to the schema before the AI log. Everything added by later
	// migrations is dropped here too, so the ones that re-run below start from
	// a faithful v6 state. Keep this list in step with new migrations.
	if _, err := s.DB().Exec(`DROP TABLE ai_log; DROP TABLE note_suggestions; DROP TABLE note_versions; ALTER TABLE media DROP COLUMN faces; ALTER TABLE media DROP COLUMN review; DROP TABLE IF EXISTS files; ALTER TABLE users DROP COLUMN totp_secret; ALTER TABLE users DROP COLUMN totp_enabled; ALTER TABLE users DROP COLUMN totp_recovery; ALTER TABLE users DROP COLUMN totp_last_step; DROP TABLE IF EXISTS case_tasks; ALTER TABLE cases DROP COLUMN assignee_id; DROP TABLE account_avatars; ALTER TABLE account_snapshots DROP COLUMN avatar_id; DROP TABLE channel_videos; DROP TABLE channel_jobs; DROP TABLE deleted_video_files; DROP TABLE person_suggestions; PRAGMA user_version = 6`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkSplit(t, s, ai.ID)
	if p, _ := s.GetPerson(ctx, human.ID); p.Notes != human.Notes {
		t.Errorf("notes without AI reports changed: %q", p.Notes)
	}
	// The history starts with the notes as they were found.
	if v, _ := s.ListNoteVersions(ctx, human.ID); len(v) != 1 || v[0].Notes != human.Notes || v[0].Author != "" {
		t.Errorf("history: %+v", v)
	}
}

func TestAILogTransferAndMerge(t *testing.T) {
	ctx := context.Background()
	src, dst := openFile(t), openFile(t)
	p := Person{Name: "A"}
	src.CreatePerson(ctx, &p)
	src.AddAILog(ctx, &AILogEntry{PersonID: p.ID, Source: "ai:x", Text: "report"})
	d, err := src.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// A person of an older export, with the reports still in the notes.
	d.People = append(d.People, Person{ID: "old", Name: "Old", Notes: oldNotes, CreatedAt: now(), UpdatedAt: now()})
	raw, _ := json.Marshal(d)
	if _, err := dst.Import(ctx, raw); err != nil {
		t.Fatal(err)
	}
	checkSplit(t, dst, "old")
	if log, _ := dst.ListAILog(ctx, p.ID); len(log) != 1 || log[0].Text != "report" {
		t.Fatalf("imported log: %+v", log)
	}
	if err := dst.MergePeople(ctx, "old", p.ID); err != nil {
		t.Fatal(err)
	}
	if log, _ := dst.ListAILog(ctx, "old"); len(log) != 4 {
		t.Errorf("merged log: %+v", log)
	}
}

func openFile(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
