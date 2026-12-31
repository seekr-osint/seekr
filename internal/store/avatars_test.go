package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestAccountAvatarHistory(t *testing.T) {
	st := open(t)
	ctx := context.Background()
	p := &Person{Name: "Jane"}
	if err := st.CreatePerson(ctx, p); err != nil {
		t.Fatal(err)
	}
	a := &Account{PersonID: p.ID, Service: "GitHub", Username: "jane", AvatarURL: "https://x/a.png"}
	if err := st.UpsertAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	same := func(old, new []byte) bool { return old[0] == new[0] }
	save := func(data string, wantChanged bool, wantSnapshots int) []AccountSnapshot {
		t.Helper()
		changed, err := st.SaveAccountAvatar(ctx, a.ID, "image/png", []byte(data), same)
		if err != nil {
			t.Fatal(err)
		}
		h, err := st.AccountHistory(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if changed != wantChanged || len(h) != wantSnapshots || h[0].AvatarID == "" {
			t.Errorf("saving %q: changed %v, %d snapshots: %+v", data, changed, len(h), h)
		}
		return h
	}
	first := save("a1", false, 1)[0].AvatarID
	save("a1", false, 1)
	save("a2", false, 1) // the same picture, compressed again
	h := save("b1", true, 2)
	if _, data, err := st.AccountAvatar(ctx, a.ID, h[1].AvatarID); err != nil || !bytes.Equal(data, []byte("a1")) {
		t.Errorf("old picture: %q %v", data, err)
	}
	if h := save("a1", true, 3); h[0].AvatarID != first {
		t.Error("a picture that is back should reuse the stored copy")
	}

	// A changed profile gets its picture linked, also when it is the same.
	a.Bio = "new"
	if err := st.UpsertAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	if h := save("a1", false, 4); h[0].AvatarID != first || h[0].Bio != "new" {
		t.Errorf("snapshot after a new bio: %+v", h[0])
	}
	if _, _, err := st.AccountAvatar(ctx, "other", first); !errors.Is(err, ErrNotFound) {
		t.Errorf("picture of another account: %v", err)
	}

	// Merging a person with the same account keeps both histories and videos.
	o := &Person{Name: "J."}
	st.CreatePerson(ctx, o)
	b := &Account{PersonID: o.ID, Service: "GitHub", Username: "jane", AvatarURL: "https://x/c.png"}
	st.UpsertAccount(ctx, b)
	st.SaveAccountAvatar(ctx, b.ID, "image/png", []byte("a1"), nil)
	st.SaveAccountAvatar(ctx, b.ID, "image/png", []byte("c1"), nil)
	if err := st.AddChannelVideo(ctx, &ChannelVideo{AccountID: b.ID, VideoID: "v", Status: VideoSaved, File: "f.mp4", Size: 5}); err != nil {
		t.Fatal(err)
	}
	if err := st.MergePeople(ctx, p.ID, o.ID); err != nil {
		t.Fatal(err)
	}
	h, _ = st.AccountHistory(ctx, a.ID)
	if len(h) != 6 {
		t.Errorf("%d snapshots after the merge", len(h))
	}
	for _, s := range h {
		if _, _, err := st.AccountAvatar(ctx, a.ID, s.AvatarID); err != nil {
			t.Errorf("picture of snapshot %+v: %v", s, err)
		}
	}
	if v, _ := st.ListChannelVideos(ctx, a.ID); len(v) != 1 {
		t.Errorf("videos after the merge: %+v", v)
	}
	if f, _ := st.DeletedVideoFiles(ctx); len(f) != 0 {
		t.Errorf("the merge dropped files: %v", f)
	}
	// Deleting the person queues the files.
	if err := st.DeletePerson(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if f, _ := st.DeletedVideoFiles(ctx); len(f) != 1 || f[0] != "f.mp4" {
		t.Errorf("files to delete: %v", f)
	}
}
