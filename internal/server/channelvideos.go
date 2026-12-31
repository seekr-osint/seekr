package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

// Channel downloads (#2): seekr can keep the videos of a YouTube account, on
// request or automatically, within limits set per account. The files are kept
// in VideosDir, not in the database, so backups stay small.

const (
	// defaultVideoStorageMB limits the files of all accounts together.
	defaultVideoStorageMB = 10 << 10
	// minFreeDisk is left free on the disk whatever the limits say.
	minFreeDisk = 1 << 30
	// maxChannelFailures ends a run after this many failures in a row: the
	// site is then usually blocking the server.
	maxChannelFailures = 3
	// minVideoRoom is the smallest remaining space worth a download.
	minVideoRoom = 1 << 20
)

var defaultChannelOptions = store.ChannelOptions{
	MaxVideos: 10, MaxMB: 200, MaxTotalMB: 2000, MaxMinutes: 30, Quality: "720", EveryHours: 24,
}

var (
	channelQualities = []string{"audio", "360", "480", "720", "1080"}
	youtubePathRe    = regexp.MustCompile(`^/(@[^/?#]+|(?:channel|c|user)/[^/?#]+)`)
	youtubeIDRe      = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	videoTypes       = map[string]string{".mp4": "video/mp4", ".webm": "video/webm", ".mkv": "video/x-matroska", ".m4a": "audio/mp4", ".mp3": "audio/mpeg", ".opus": "audio/ogg"}
)

// channelSlot lets one channel be downloaded at a time.
var channelSlot = make(chan struct{}, 1)

// channelRuns are the downloads going on, by account.
type channelRuns struct {
	mu   sync.Mutex
	runs map[string]*channelRun
}

type channelRun struct {
	cancel context.CancelFunc
	State  string `json:"state"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
}

func (c *channelRuns) start(id string, cancel context.CancelFunc) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runs[id] != nil {
		return false
	}
	if c.runs == nil {
		c.runs = map[string]*channelRun{}
	}
	c.runs[id] = &channelRun{cancel: cancel, State: "Waiting for another download to finish"}
	return true
}

func (c *channelRuns) update(id, state string, done, total int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.runs[id]; r != nil {
		r.State, r.Done, r.Total = state, done, total
	}
}

func (c *channelRuns) end(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.runs, id)
}

func (c *channelRuns) get(id string) *channelRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.runs[id]; r != nil {
		cp := *r
		return &cp
	}
	return nil
}

func (c *channelRuns) stop(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.runs[id]
	if r != nil {
		r.cancel()
	}
	return r != nil
}

// channelURL returns the address of a YouTube account's channel, or "" when
// the account is on another site.
func channelURL(a store.Account) string {
	if u, err := url.Parse(a.URL); err == nil && a.URL != "" {
		switch strings.ToLower(u.Hostname()) {
		case "youtube.com", "www.youtube.com", "m.youtube.com":
			if m := youtubePathRe.FindString(u.EscapedPath()); m != "" {
				return "https://www.youtube.com" + m
			}
		}
	}
	if strings.EqualFold(a.Service, "YouTube") && a.Username != "" {
		return "https://www.youtube.com/@" + url.PathEscape(strings.TrimPrefix(a.Username, "@"))
	}
	return ""
}

func validateChannelOptions(o store.ChannelOptions) error {
	for _, f := range []struct {
		name     string
		v        int
		min, max int
	}{
		{"max_videos", o.MaxVideos, 1, 500}, {"max_mb", o.MaxMB, 1, 10000}, {"max_total_mb", o.MaxTotalMB, 1, 1000000},
		{"max_minutes", o.MaxMinutes, 1, 1440}, {"every_hours", o.EveryHours, 6, 720},
	} {
		if f.v < f.min || f.v > f.max {
			return fmt.Errorf("%s must be between %d and %d", f.name, f.min, f.max)
		}
	}
	if !slices.Contains(channelQualities, o.Quality) {
		return fmt.Errorf("quality must be one of %s", strings.Join(channelQualities, ", "))
	}
	if o.Since != "" {
		if _, err := time.Parse(time.DateOnly, o.Since); err != nil {
			return errors.New("since must be a date like 2026-01-31")
		}
	}
	return nil
}

// channelJob returns the setup of an account, or the defaults.
func (s *Server) channelJob(ctx context.Context, accountID string) (store.ChannelJob, error) {
	j, err := s.Store.GetChannelJob(ctx, accountID)
	if errors.Is(err, store.ErrNotFound) {
		return store.ChannelJob{AccountID: accountID, Options: defaultChannelOptions}, nil
	}
	return j, err
}

// channelAccount loads the account in the URL and refuses other sites.
func (s *Server) channelAccount(w http.ResponseWriter, r *http.Request) (store.Account, bool) {
	a, err := s.Store.GetAccount(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return a, false
	}
	if channelURL(a) == "" {
		writeError(w, http.StatusBadRequest, "videos can only be downloaded from YouTube accounts")
		return a, false
	}
	return a, true
}

func (s *Server) handleChannelVideos(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, ok := s.channelAccount(w, r)
	if !ok {
		return
	}
	job, err := s.channelJob(ctx, a.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	videos, err := s.Store.ListChannelVideos(ctx, a.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job": job, "videos": videos, "run": s.channels.get(a.ID), "channel_url": channelURL(a),
		"yt_dlp": findTool(ytdlpTool) != "", "ffmpeg": findTool(ffmpegTool) != "",
	})
}

func (s *Server) handleSaveChannelJob(w http.ResponseWriter, r *http.Request) {
	a, ok := s.channelAccount(w, r)
	if !ok {
		return
	}
	job, err := s.channelJob(r.Context(), a.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	body := struct {
		Options store.ChannelOptions `json:"options"`
		Auto    bool                 `json:"auto"`
	}{job.Options, job.Auto}
	if !readJSON(w, r, &body) {
		return
	}
	if err := validateChannelOptions(body.Options); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Store.SaveChannelJob(r.Context(), a.ID, body.Options, body.Auto); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.handleChannelVideos(w, r)
}

func (s *Server) handleRunChannelJob(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, ok := s.channelAccount(w, r)
	if !ok {
		return
	}
	if findTool(ytdlpTool) == "" {
		writeError(w, http.StatusServiceUnavailable, `yt-dlp is not installed on the server. Install it with: pipx install "yt-dlp[default]"`)
		return
	}
	job, err := s.channelJob(ctx, a.ID)
	if err == nil {
		// Without saved options the defaults are stored, so the outcome has a place.
		if _, gerr := s.Store.GetChannelJob(ctx, a.ID); errors.Is(gerr, store.ErrNotFound) {
			err = s.Store.SaveChannelJob(ctx, a.ID, job.Options, false)
		}
	}
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !s.startChannelJob(actorFrom(ctx), a, job.Options) {
		writeError(w, http.StatusConflict, "a download for this account is already running")
		return
	}
	writeJSON(w, http.StatusAccepted, s.channels.get(a.ID))
}

func (s *Server) handleStopChannelJob(w http.ResponseWriter, r *http.Request) {
	if !s.channels.stop(urlParam(r, "id")) {
		writeError(w, http.StatusConflict, "no download is running")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChannelVideoFile(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.GetChannelVideo(r.Context(), urlParam(r, "id"), urlParam(r, "vid"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if v.File == "" {
		writeError(w, http.StatusNotFound, "there is no file for this video")
		return
	}
	f, err := os.Open(filepath.Join(s.VideosDir, filepath.Base(v.File)))
	if err != nil {
		writeError(w, http.StatusNotFound, "the video file is missing on the server")
		return
	}
	defer f.Close()
	ext := filepath.Ext(v.File)
	ct := videoTypes[ext]
	if ct == "" || r.URL.Query().Get("download") != "" {
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": safeFileName(truncate(v.Title, 150) + " [" + v.VideoID + "]" + ext)}))
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (s *Server) handleRemoveChannelVideo(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RemoveChannelVideo(r.Context(), urlParam(r, "id"), urlParam(r, "vid")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.removeDeletedVideos(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// removeDeletedVideos deletes the files of videos that are no longer in the
// database. A file that cannot be deleted stays on the list for later.
func (s *Server) removeDeletedVideos(ctx context.Context) {
	if s.VideosDir == "" {
		return
	}
	files, err := s.Store.DeletedVideoFiles(ctx)
	if err != nil {
		s.Log.Warn("listing deleted videos failed", "err", err)
		return
	}
	for _, f := range files {
		if f == filepath.Base(f) {
			if err := os.Remove(filepath.Join(s.VideosDir, f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				s.Log.Warn("deleting a video file failed", "file", f, "err", err)
				continue
			}
		}
		s.Store.ForgetVideoFile(ctx, f)
	}
}

// startDueChannelJobs starts the automatic downloads whose pause is over.
func (s *Server) startDueChannelJobs(ctx context.Context) {
	if findTool(ytdlpTool) == "" {
		return
	}
	due, err := s.Store.DueChannelJobs(ctx, time.Now())
	if err != nil {
		s.Log.Warn("listing due channel downloads failed", "err", err)
		return
	}
	for _, j := range due {
		if a, err := s.Store.GetAccount(ctx, j.AccountID); err == nil && a.Status != store.AccountRejected && channelURL(a) != "" {
			s.startChannelJob(actorFrom(ctx), a, j.Options)
		}
	}
}

// startChannelJob downloads new videos of an account in the background. It
// returns false when a download for the account is already going on.
func (s *Server) startChannelJob(actor *Actor, a store.Account, o store.ChannelOptions) bool {
	ctx, cancel := context.WithCancel(WithActor(s.lifetime, actor))
	if !s.channels.start(a.ID, cancel) {
		cancel()
		return false
	}
	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer s.channels.end(a.ID)
		defer cancel()
		var note string
		var err error
		select {
		case channelSlot <- struct{}{}:
			note, err = s.downloadChannel(ctx, a, o)
			<-channelSlot
		case <-ctx.Done():
		}
		errText := ""
		if ctx.Err() != nil {
			note = strings.TrimSpace("Stopped. " + note)
		} else if err != nil {
			errText = err.Error()
		}
		if err := s.Store.FinishChannelJob(context.WithoutCancel(ctx), a.ID, note, errText); err != nil {
			s.Log.Warn("saving the channel download failed", "err", err)
		}
	}()
	return true
}

type channelEntry struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Duration float64 `json:"duration"`
}

// listChannel returns the newest n videos of a channel tab.
func (s *Server) listChannel(ctx context.Context, a store.Account, tab string, n int) ([]channelEntry, error) {
	dir, err := os.MkdirTemp("", "seekr-channel-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	conn, sess, err := s.ytdlpConnection(ctx, dir, "www.youtube.com", a.PersonID)
	if err != nil {
		return nil, err
	}
	args := append([]string{"--ignore-config", "--no-warnings", "--no-progress", "--no-cache-dir", "--use-extractors", "default,-generic",
		"--flat-playlist", "--playlist-items", "1:" + strconv.Itoa(n), "--print", "%(.{id,title,duration})j",
		"--socket-timeout", "30", "--retries", "2"}, conn...)
	lctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out, stderr, err := runMedia(lctx, dir, findTool(ytdlpTool), append(args, "--", channelURL(a)+"/"+tab)...)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		msg := ytdlpError(string(stderr))
		if strings.Contains(msg, "does not have a "+tab+" tab") {
			return nil, nil
		}
		if sess != nil {
			if reason, pause := ytdlpChallenge(sess.Domain, msg); reason != "" {
				s.sessionOutcome(ctx, sess.Domain, "paused", reason, pause)
			} else {
				s.noteSessionUse(ctx, sess.Domain, "error: "+msg)
			}
		}
		return nil, fmt.Errorf("the channel could not be read: %s", msg)
	}
	if sess != nil {
		s.noteSessionUse(ctx, sess.Domain, "ok")
	}
	var entries []channelEntry
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for {
		var e channelEntry
		if err := dec.Decode(&e); err != nil {
			break // the end, or a line cut off by the output limit
		}
		if youtubeIDRe.MatchString(e.ID) {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

// videoGone reports errors about one video that a retry does not change.
func videoGone(msg string) bool {
	low := strings.ToLower(msg)
	for _, w := range []string{"private video", "members-only", "join this channel", "has been removed", "video unavailable", "confirm your age", "payment", "not available in your country", "copyright"} {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

// notYetOut reports announced videos.
func notYetOut(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "premieres in") || strings.Contains(low, "live event will begin")
}

func siteBlocks(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "not a bot") || strings.Contains(low, "429") || strings.Contains(low, "too many requests")
}

// errVideoTooBig is returned when a download passes its size limit.
var errVideoTooBig = errors.New("larger than the size limit")

// downloadChannel fetches the new videos of a channel. The note sums up what
// happened, also when it returns an error.
func (s *Server) downloadChannel(ctx context.Context, a store.Account, o store.ChannelOptions) (note string, err error) {
	if err := os.MkdirAll(s.VideosDir, 0o700); err != nil {
		return "", errors.New("the folder for videos could not be created")
	}
	// Leftovers of downloads cut off by a crash; only one channel runs at a time.
	if old, _ := filepath.Glob(filepath.Join(s.VideosDir, ".download-*")); len(old) > 0 {
		for _, d := range old {
			os.RemoveAll(d)
		}
	}
	s.channels.update(a.ID, "Reading the channel", 0, 0)
	entries, err := s.listChannel(ctx, a, "videos", o.MaxVideos)
	if err != nil {
		return "", err
	}
	if o.Shorts {
		shorts, err := s.listChannel(ctx, a, "shorts", o.MaxVideos)
		if err != nil {
			return "", err
		}
		entries = append(entries, shorts...)
	}
	known := map[string]bool{}
	have, err := s.Store.ListChannelVideos(ctx, a.ID)
	if err != nil {
		return "", err
	}
	for _, v := range have {
		known[v.VideoID] = true
	}
	var fresh []channelEntry
	for _, e := range entries {
		if !known[e.ID] {
			known[e.ID] = true
			fresh = append(fresh, e)
		}
	}

	saved, skipped, failed, inRow := 0, 0, 0, 0
	lastFailure := ""
	summary := func() string {
		n := fmt.Sprintf("%d new, %d outside the limits", saved, skipped)
		if failed > 0 {
			n += fmt.Sprintf(", %d failed (%s)", failed, lastFailure)
		}
		return n
	}
	for i, e := range fresh {
		s.channels.update(a.ID, "Downloading "+truncate(e.Title, 80), i, len(fresh))
		v := store.ChannelVideo{AccountID: a.ID, VideoID: e.ID, Title: truncate(e.Title, 300), URL: "https://www.youtube.com/watch?v=" + e.ID, Seconds: e.Duration}
		skip := func(reason string) error {
			v.Status, v.Note = store.VideoSkipped, reason
			skipped++
			return s.Store.AddChannelVideo(ctx, &v)
		}
		if e.Duration > float64(o.MaxMinutes*60) {
			if err := skip(fmt.Sprintf("longer than %d minutes", o.MaxMinutes)); err != nil {
				return summary(), err
			}
			continue
		}
		own := int64(o.MaxMB) << 20
		room, why, err := s.videoRoom(ctx, a.ID, o)
		if err != nil {
			return summary(), err
		}
		if room < minVideoRoom {
			return summary(), errors.New(why)
		}
		err = s.downloadChannelVideo(ctx, a, o, min(own, room), &v)
		if ctx.Err() != nil {
			return summary(), ctx.Err()
		}
		var ue *userError
		if errors.As(err, &ue) && ue.status == http.StatusRequestEntityTooLarge {
			err = errVideoTooBig
		}
		switch {
		case err != nil && notYetOut(err.Error()):
			// Looked at again next time.
		case err == nil:
			saved, inRow = saved+1, 0
		case errors.Is(err, errVideoTooBig) && room < own:
			// It might fit the limit per video, just not what is left.
			return summary(), errors.New(why)
		case errors.Is(err, errVideoTooBig):
			if err := skip(fmt.Sprintf("larger than %d MB", o.MaxMB)); err != nil {
				return summary(), err
			}
		case errors.As(err, &ue) && (ue.status == http.StatusUnprocessableEntity || (ue.status == http.StatusBadGateway && videoGone(ue.msg) && !siteBlocks(ue.msg))):
			if err := skip(ue.msg); err != nil {
				return summary(), err
			}
		default:
			failed++
			inRow++
			lastFailure = truncate(err.Error(), 300)
			var sb *sessionBlocked
			if errors.As(err, &sb) || siteBlocks(err.Error()) || inRow >= maxChannelFailures {
				return summary(), err
			}
			s.Log.Debug("channel video failed", "video", e.ID, "err", err)
		}
	}
	return summary(), nil
}

// videoRoom returns how many bytes may still be stored, and which limit is
// the tightest.
func (s *Server) videoRoom(ctx context.Context, accountID string, o store.ChannelOptions) (int64, string, error) {
	used, err := s.Store.ChannelVideoBytes(ctx, accountID)
	if err != nil {
		return 0, "", err
	}
	room := int64(o.MaxTotalMB)<<20 - used
	why := fmt.Sprintf("the limit of %d MB for this account is used up", o.MaxTotalMB)
	total := defaultVideoStorageMB
	if n, err := strconv.Atoi(strings.TrimSpace(s.Store.GetSetting(ctx, "video_storage_limit", ""))); err == nil {
		total = n
	}
	if total > 0 {
		all, err := s.Store.ChannelVideoBytes(ctx, "")
		if err != nil {
			return 0, "", err
		}
		if left := int64(total)<<20 - all; left < room {
			room, why = left, fmt.Sprintf("the limit of %d MB for the videos of all accounts (Settings) is used up", total)
		}
	}
	if free, ok := diskFree(s.VideosDir); ok {
		// Merging picture and sound needs the space twice for a moment.
		if left := (int64(min(free, 1<<62)) - minFreeDisk) / 2; left < room {
			room, why = left, "the disk is almost full"
		}
	}
	return room, why, nil
}

// downloadChannelVideo downloads one video of at most limit bytes and stores it.
func (s *Server) downloadChannelVideo(ctx context.Context, a store.Account, o store.ChannelOptions, limit int64, v *store.ChannelVideo) error {
	dir, err := os.MkdirTemp(s.VideosDir, ".download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	dctx, cancel := context.WithTimeout(ctx, videoTimeout)
	defer cancel()
	// yt-dlp checks the size only when the site states it, and per stream.
	// Merging keeps the streams and the result side by side for a moment.
	var tooBig atomic.Bool
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-dctx.Done():
				return
			case <-t.C:
				if dirSize(dir) > 2*limit+8<<20 {
					tooBig.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	file, meta, err := s.downloadVideoWithin(dctx, dir, v.URL, a.PersonID, videoLimits{Bytes: limit, Seconds: o.MaxMinutes * 60, Quality: o.Quality, Since: o.Since, MP4: true})
	cancel()
	<-watched
	if d, perr := time.Parse("20060102", meta.UploadDate); perr == nil {
		v.Uploaded = d.Format(time.DateOnly)
	}
	if meta.Duration > 0 {
		v.Seconds = meta.Duration
	}
	switch {
	case tooBig.Load():
		return errVideoTooBig
	case err != nil:
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return errors.New("the download took too long")
		}
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	h := sha256.New()
	v.Size, err = io.Copy(h, f)
	f.Close()
	if err != nil {
		return err
	}
	if v.Size > limit {
		v.Size = 0
		return errVideoTooBig
	}
	v.SHA256, v.Status, v.ID = hex.EncodeToString(h.Sum(nil)), store.VideoSaved, store.NewID()
	v.File = v.ID + strings.ToLower(filepath.Ext(file))
	dst := filepath.Join(s.VideosDir, v.File)
	if err := os.Rename(file, dst); err != nil {
		return err
	}
	os.Chmod(dst, 0o600)
	// Fails when the account was deleted in the meantime.
	if err := s.Store.AddChannelVideo(ctx, v); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}

func dirSize(dir string) (n int64) {
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if fi, err := f.Info(); err == nil {
			n += fi.Size()
		}
	}
	return n
}
