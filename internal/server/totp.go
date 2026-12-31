package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// Two-factor login uses TOTP (RFC 6238): a 6-digit code from an app such as
// Aegis, 1Password or Google Authenticator, changing every 30 seconds. Each
// user also gets eight one-time recovery codes, shown once when enabling.

const (
	totpPeriod       = 30
	totpDigits       = 6
	totpMaxFailures  = 5
	totpChallengeTTL = 5 * time.Minute
	recoveryCodes    = 8
	recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// newTOTPSecret returns a random 160-bit secret in base32.
func newTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return totpEncoding.EncodeToString(b), nil
}

func decodeTOTPSecret(s string) ([]byte, error) {
	return totpEncoding.DecodeString(strings.ToUpper(strings.TrimSpace(s)))
}

// totpAt computes the code for one time step.
func totpAt(key []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, code%1000000)
}

// matchTOTP checks a code against the current time step and the one before
// and after it (clock drift). It returns the step the code belongs to.
func matchTOTP(key []byte, code string, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != totpDigits {
		return 0, false
	}
	step := now.Unix() / totpPeriod
	for d := int64(-1); d <= 1; d++ {
		if hmac.Equal([]byte(totpAt(key, step+d)), []byte(code)) {
			return step + d, true
		}
	}
	return 0, false
}

// otpauthURL is the address an authenticator app reads the secret from.
func otpauthURL(account, secret string) string {
	return fmt.Sprintf("otpauth://totp/seekr:%s?secret=%s&issuer=seekr&algorithm=SHA1&digits=%d&period=%d",
		url.PathEscape(account), secret, totpDigits, totpPeriod)
}

// normalizeRecovery makes a typed recovery code comparable: no dashes, spaces
// or capitals.
func normalizeRecovery(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.NewReplacer("-", "", " ", "").Replace(s)
}

// newRecoveryCodes returns the codes to show the user once, and their hashes
// for storage.
func newRecoveryCodes() (shown []string, hashes []string, err error) {
	for i := 0; i < recoveryCodes; i++ {
		b := make([]byte, 10)
		if _, err := rand.Read(b); err != nil {
			return nil, nil, err
		}
		raw := make([]byte, 10)
		for j := range raw {
			raw[j] = recoveryAlphabet[int(b[j])%len(recoveryAlphabet)]
		}
		code := string(raw[:5]) + "-" + string(raw[5:])
		shown = append(shown, code)
		hashes = append(hashes, store.HashToken(normalizeRecovery(code)))
	}
	return shown, hashes, nil
}

// loginChallenges holds the logins that passed the password and wait for a
// second factor. They expire after a few minutes.
type loginChallenges struct {
	mu sync.Mutex
	m  map[string]*loginChallenge
}

type loginChallenge struct {
	userID   string
	expires  time.Time
	failures int
}

func (c *loginChallenges) add(userID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*loginChallenge{}
	}
	now := time.Now()
	for id, ch := range c.m {
		if now.After(ch.expires) {
			delete(c.m, id)
		}
	}
	id := newToken()
	c.m[id] = &loginChallenge{userID: userID, expires: now.Add(totpChallengeTTL)}
	return id
}

// fail counts a wrong code. It returns false when the challenge is spent.
func (c *loginChallenges) fail(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.m[id]
	if !ok {
		return false
	}
	ch.failures++
	if ch.failures >= totpMaxFailures {
		delete(c.m, id)
		return false
	}
	return true
}

// take returns the user of a live challenge.
func (c *loginChallenges) take(id string, done bool) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.m[id]
	if !ok || time.Now().After(ch.expires) {
		delete(c.m, id)
		return "", false
	}
	if done {
		delete(c.m, id)
	}
	return ch.userID, true
}

// handleTwoFactorStatus tells the signed-in user whether two-factor login is on.
func (s *Server) handleTwoFactorStatus(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	if u == nil {
		writeError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	t, err := s.Store.GetTOTP(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": t.Enabled, "setup_pending": t.Secret != "" && !t.Enabled})
}

// handleTwoFactorSetup starts enabling two-factor login: it creates a secret
// and returns it. Nothing changes until a code from the app is confirmed.
func (s *Server) handleTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	if u == nil {
		writeError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	t, err := s.Store.GetTOTP(r.Context(), u.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if t.Enabled {
		writeError(w, http.StatusConflict, "two-factor login is already on: turn it off first")
		return
	}
	secret, err := newTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sealed, err := s.Store.SealSecret(secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not store the secret: "+err.Error())
		return
	}
	if err := s.Store.SetTOTPSecret(r.Context(), u.ID, sealed); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret, "otpauth_url": otpauthURL(u.Username, secret)})
}

// handleTwoFactorEnable confirms the setup with a code and returns the
// recovery codes, which are never shown again.
func (s *Server) handleTwoFactorEnable(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(ctx)
	if u == nil {
		writeError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	t, err := s.Store.GetTOTP(ctx, u.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if t.Enabled {
		writeError(w, http.StatusConflict, "two-factor login is already on")
		return
	}
	if t.Secret == "" {
		writeError(w, http.StatusBadRequest, "start the setup first")
		return
	}
	secret, err := s.Store.OpenSecret(t.Secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "stored secret is damaged")
		return
	}
	step, ok := matchTOTP(key, body.Code, time.Now())
	if !ok {
		writeError(w, http.StatusBadRequest, "that code is not right: check the time on your device and try the current code")
		return
	}
	shown, hashes, err := newRecoveryCodes()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := s.Store.AcceptTOTPStep(ctx, u.ID, step); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.Store.EnableTOTP(ctx, u.ID, hashes); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "recovery_codes": shown})
}

// handleTwoFactorDisable turns two-factor login off after the password is checked.
func (s *Server) handleTwoFactorDisable(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	if u == nil {
		writeError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(body.Password)) != nil {
		writeError(w, http.StatusBadRequest, "the password is not right")
		return
	}
	if err := s.Store.DisableTOTP(r.Context(), u.ID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
}

// handleAdminResetTwoFactor turns two-factor login off for another user, for
// someone who lost the device. The user can then sign in with the password
// and set it up again.
func (s *Server) handleAdminResetTwoFactor(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	if _, err := s.Store.GetUser(r.Context(), id); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.Store.DisableTOTP(r.Context(), id); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
}

// handleLoginTwoFactor finishes a login that needs a second factor. It takes
// the challenge from handleLogin and either a code or a recovery code.
func (s *Server) handleLoginTwoFactor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body struct {
		Challenge    string `json:"challenge"`
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	userID, ok := s.challenges.take(body.Challenge, false)
	if !ok {
		writeError(w, http.StatusUnauthorized, "the sign-in expired: sign in again")
		return
	}
	u, err := s.Store.GetUser(ctx, userID)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "the sign-in expired: sign in again")
		return
	}
	t, err := s.Store.GetTOTP(ctx, userID)
	if err != nil || !t.Enabled {
		writeError(w, http.StatusUnauthorized, "the sign-in expired: sign in again")
		return
	}
	valid := false
	if rc := normalizeRecovery(body.RecoveryCode); rc != "" {
		valid, err = s.Store.UseRecoveryCode(ctx, userID, store.HashToken(rc))
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
	} else if secret, err := s.Store.OpenSecret(t.Secret); err == nil {
		if key, err := decodeTOTPSecret(secret); err == nil {
			if step, ok := matchTOTP(key, body.Code, time.Now()); ok {
				valid, err = s.Store.AcceptTOTPStep(ctx, userID, step)
				if err != nil {
					s.writeStoreError(w, err)
					return
				}
			}
		}
	}
	if !valid {
		if !s.challenges.fail(body.Challenge) {
			writeError(w, http.StatusUnauthorized, "too many wrong codes: sign in again")
			return
		}
		writeError(w, http.StatusUnauthorized, "the code is not right")
		return
	}
	s.challenges.take(body.Challenge, true)
	if err := s.startSession(w, r, u); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}
