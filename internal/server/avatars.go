package server

import (
	"bytes"
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/imagex"
	"github.com/seekr-osint/seekr/internal/store"
)

// Profile picture history (#68): seekr keeps a copy of every profile picture
// it sees, because the address stops working once the picture is replaced.

const (
	// maxAvatar limits one kept profile picture.
	maxAvatar = 5 << 20
)

// avatarSlots limits parallel picture downloads in the background.
var avatarSlots = make(chan struct{}, 4)

// samePicture reports whether two files show the same picture. Sites often
// re-compress pictures, so identical bytes are not needed. Nearly flat
// pictures have an empty hash that says nothing; only equal bytes count then.
func samePicture(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	ha, hb := imagex.DHash(a), imagex.DHash(b)
	const flat = "0000000000000000"
	if d := imagex.Distance(ha, flat); d < 6 {
		return false
	}
	d := imagex.Distance(ha, hb)
	return d >= 0 && d <= 1
}

// keepAvatar downloads the profile picture of a stored account into its
// history. It reports whether the picture replaced a different one. Failures
// are only logged: the profile data is stored either way.
func (s *Server) keepAvatar(ctx context.Context, a store.Account) bool {
	if a.AvatarURL == "" || a.Status == store.AccountRejected || s.Store.GetSetting(ctx, "avatar_history", "") == "false" {
		return false
	}
	// The address comes from a web page, not from the user, so it must never
	// reach the local network: fetchImage enforces that for system actors.
	sys := WithActor(ctx, &Actor{Name: "profile history", Via: "system", Scope: store.ScopeWrite, Admin: true})
	data, mime, err := s.fetchImage(sys, s.clientsFor(ctx, a.PersonID).HTTP, a.AvatarURL)
	if err != nil {
		s.Log.Debug("profile picture not kept", "service", a.Service, "err", err)
		return false
	}
	if len(data) > maxAvatar {
		s.Log.Debug("profile picture not kept: too large", "service", a.Service, "bytes", len(data))
		return false
	}
	changed, err := s.Store.SaveAccountAvatar(sys, a.ID, mime, data, samePicture)
	if err != nil {
		s.Log.Warn("saving a profile picture failed", "service", a.Service, "err", err)
	}
	return changed && err == nil
}

// keepAvatars does the same for many accounts in the background, so a scan
// does not wait for the pictures.
func (s *Server) keepAvatars(ctx context.Context, accs []store.Account) {
	if len(accs) == 0 {
		return
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer cancel()
		var wg sync.WaitGroup
		for _, a := range accs {
			avatarSlots <- struct{}{}
			wg.Go(func() {
				defer func() { <-avatarSlots }()
				s.keepAvatar(bg, a)
			})
		}
		wg.Wait()
	}()
}

func (s *Server) handleAccountAvatar(w http.ResponseWriter, r *http.Request) {
	mime, data, err := s.Store.AccountAvatar(r.Context(), urlParam(r, "id"), urlParam(r, "aid"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !allowedImageTypes[mime] {
		mime = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}
