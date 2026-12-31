package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/config"
)

// RFC 6238, appendix B: the SHA-1 secret "12345678901234567890" at time 59
// gives 94287082 (8 digits), so the 6-digit code is 287082.
func TestTOTPMatchesRFC6238(t *testing.T) {
	key := []byte("12345678901234567890")
	if got := totpAt(key, 59/30); got != "287082" {
		t.Fatalf("totpAt = %s, want 287082", got)
	}
	if step, ok := matchTOTP(key, "287082", time.Unix(59, 0)); !ok || step != 1 {
		t.Fatalf("matchTOTP at 59s: %d %v", step, ok)
	}
	// One step of clock drift is accepted, two are not.
	if _, ok := matchTOTP(key, "287082", time.Unix(59+30, 0)); !ok {
		t.Fatal("one step late should match")
	}
	if _, ok := matchTOTP(key, "287082", time.Unix(59+60, 0)); ok {
		t.Fatal("two steps late should not match")
	}
}

func TestTwoFactorLoginFlow(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Auth.Enabled = true })
	e.do("POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "correct horse"}, nil)

	// Setup gives a secret; nothing is active until a code is confirmed.
	var setup struct {
		Secret     string `json:"secret"`
		OtpauthURL string `json:"otpauth_url"`
	}
	if code := e.do("POST", "/api/auth/2fa/setup", nil, &setup); code != 200 {
		t.Fatalf("setup: %d", code)
	}
	if !strings.HasPrefix(setup.OtpauthURL, "otpauth://totp/seekr:admin?secret=") {
		t.Fatalf("otpauth url: %s", setup.OtpauthURL)
	}
	key, err := decodeTOTPSecret(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if code := e.do("POST", "/api/auth/2fa/enable", map[string]string{"code": "000000"}, nil); code != http.StatusBadRequest {
		t.Fatalf("wrong code on enable: %d", code)
	}
	now := time.Now()
	var enabled struct {
		Recovery []string `json:"recovery_codes"`
	}
	if code := e.do("POST", "/api/auth/2fa/enable", map[string]string{"code": totpAt(key, now.Unix()/30)}, &enabled); code != 200 {
		t.Fatalf("enable: %d", code)
	}
	if len(enabled.Recovery) != recoveryCodes {
		t.Fatalf("recovery codes: %v", enabled.Recovery)
	}

	// The secret is stored sealed, never in plain text.
	admin, _ := e.server.Store.GetUserByName(t.Context(), "admin")
	stored, _ := e.server.Store.GetTOTP(t.Context(), admin.ID)
	if !strings.HasPrefix(stored.Secret, "enc:v1:") || strings.Contains(stored.Secret, setup.Secret) {
		t.Fatalf("secret stored as %q", stored.Secret)
	}

	// A new session needs the second factor.
	e.do("POST", "/api/auth/logout", nil, nil)
	var challenge struct {
		Required  bool   `json:"two_factor_required"`
		Challenge string `json:"challenge"`
	}
	if code := e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "correct horse"}, &challenge); code != 200 || !challenge.Required {
		t.Fatalf("login without code: %d %+v", code, challenge)
	}
	if code := e.do("GET", "/api/people", nil, nil); code != 401 {
		t.Fatalf("password alone must not sign in: %d", code)
	}
	if code := e.do("POST", "/api/auth/login/2fa", map[string]string{"challenge": challenge.Challenge, "code": "000000"}, nil); code != 401 {
		t.Fatalf("wrong code: %d", code)
	}
	// The code that enabled two-factor login cannot be used again, so the
	// sign-in uses the next one.
	good := totpAt(key, time.Now().Unix()/30+1)
	if code := e.do("POST", "/api/auth/login/2fa", map[string]string{"challenge": challenge.Challenge, "code": good}, nil); code != 200 {
		t.Fatalf("right code: %d", code)
	}
	if code := e.do("GET", "/api/people", nil, nil); code != 200 {
		t.Fatalf("after second factor: %d", code)
	}

	// A code cannot be used twice.
	e.do("POST", "/api/auth/logout", nil, nil)
	e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "correct horse"}, &challenge)
	if code := e.do("POST", "/api/auth/login/2fa", map[string]string{"challenge": challenge.Challenge, "code": good}, nil); code != 401 {
		t.Fatalf("replayed code accepted: %d", code)
	}

	// A recovery code works once.
	recovery := enabled.Recovery[0]
	if code := e.do("POST", "/api/auth/login/2fa", map[string]string{"challenge": challenge.Challenge, "recovery_code": recovery}, nil); code != 200 {
		t.Fatalf("recovery code: %d", code)
	}
	e.do("POST", "/api/auth/logout", nil, nil)
	e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "correct horse"}, &challenge)
	if code := e.do("POST", "/api/auth/login/2fa", map[string]string{"challenge": challenge.Challenge, "recovery_code": recovery}, nil); code != 401 {
		t.Fatalf("recovery code used twice: %d", code)
	}

	// Turning it off needs the password, and then a password sign-in is enough.
	e.do("POST", "/api/auth/logout", nil, nil)
	e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "correct horse"}, &challenge)
	if code := e.do("POST", "/api/auth/login/2fa", map[string]string{"challenge": challenge.Challenge, "recovery_code": enabled.Recovery[1]}, nil); code != 200 {
		t.Fatalf("second recovery code: %d", code)
	}
	if code := e.do("POST", "/api/auth/2fa/disable", map[string]string{"password": "wrong"}, nil); code != 400 {
		t.Fatalf("disable with wrong password: %d", code)
	}
	if code := e.do("POST", "/api/auth/2fa/disable", map[string]string{"password": "correct horse"}, nil); code != 200 {
		t.Fatalf("disable: %d", code)
	}
	e.do("POST", "/api/auth/logout", nil, nil)
	var plain map[string]any
	if code := e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "correct horse"}, &plain); code != 200 || plain["two_factor_required"] != nil {
		t.Fatalf("password sign-in after disabling: %d %v", code, plain)
	}
}

func TestTwoFactorChallengeGivesUpAfterFailures(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Auth.Enabled = true })
	e.do("POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "correct horse"}, nil)
	var setup struct {
		Secret string `json:"secret"`
	}
	e.do("POST", "/api/auth/2fa/setup", nil, &setup)
	key, _ := decodeTOTPSecret(setup.Secret)
	e.do("POST", "/api/auth/2fa/enable", map[string]string{"code": totpAt(key, time.Now().Unix()/30)}, nil)
	e.do("POST", "/api/auth/logout", nil, nil)

	var challenge struct {
		Challenge string `json:"challenge"`
	}
	e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "correct horse"}, &challenge)
	var last int
	for i := 0; i < totpMaxFailures+1; i++ {
		last = e.do("POST", "/api/auth/login/2fa", map[string]string{"challenge": challenge.Challenge, "code": "111111"}, nil)
	}
	if last != 401 {
		t.Fatalf("after too many failures: %d", last)
	}
	// Even the right code no longer works on this challenge.
	if code := e.do("POST", "/api/auth/login/2fa", map[string]string{"challenge": challenge.Challenge, "code": totpAt(key, time.Now().Unix()/30)}, nil); code != 401 {
		t.Fatalf("spent challenge accepted a code: %d", code)
	}
}

func TestAdminSetsAnotherUsersPassword(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Auth.Enabled = true })
	e.do("POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "correct horse"}, nil)
	e.do("POST", "/api/auth/users", map[string]string{"username": "bob", "password": "battery staple"}, nil)
	bob, _ := e.server.Store.GetUserByName(t.Context(), "bob")

	if code := e.do("PUT", "/api/auth/users/"+bob.ID+"/password", map[string]string{"password": "short"}, nil); code != 400 {
		t.Fatalf("short password: %d", code)
	}
	if code := e.do("PUT", "/api/auth/users/"+bob.ID+"/password", map[string]string{"password": "new long password"}, nil); code != 204 {
		t.Fatalf("reset: %d", code)
	}
	if code := e.do("POST", "/api/auth/login", map[string]string{"username": "bob", "password": "battery staple"}, nil); code != 401 {
		t.Fatalf("old password still works: %d", code)
	}
	if code := e.do("POST", "/api/auth/login", map[string]string{"username": "bob", "password": "new long password"}, nil); code != 200 {
		t.Fatalf("new password: %d", code)
	}
}

func TestAdminResetsTwoFactorForAUser(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Auth.Enabled = true })
	e.do("POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "correct horse"}, nil)
	e.do("POST", "/api/auth/users", map[string]string{"username": "bob", "password": "battery staple"}, nil)
	bob, _ := e.server.Store.GetUserByName(t.Context(), "bob")
	if err := e.server.Store.SetTOTPSecret(t.Context(), bob.ID, "enc:v1:unused"); err != nil {
		t.Fatal(err)
	}
	if err := e.server.Store.EnableTOTP(t.Context(), bob.ID, nil); err != nil {
		t.Fatal(err)
	}
	var users []struct {
		Username  string `json:"username"`
		TwoFactor bool   `json:"two_factor"`
	}
	e.do("GET", "/api/auth/users", nil, &users)
	if !usersHaveTwoFactor(users, "bob") {
		t.Fatalf("user list does not show two-factor: %+v", users)
	}
	if code := e.do("DELETE", "/api/auth/users/"+bob.ID+"/2fa", nil, nil); code != 200 {
		t.Fatalf("admin reset: %d", code)
	}
	// A fresh slice: decoding into the old one would keep the omitted field.
	var after []struct {
		Username  string `json:"username"`
		TwoFactor bool   `json:"two_factor"`
	}
	e.do("GET", "/api/auth/users", nil, &after)
	if usersHaveTwoFactor(after, "bob") {
		t.Fatal("two-factor still on after the reset")
	}
}

func usersHaveTwoFactor(users []struct {
	Username  string `json:"username"`
	TwoFactor bool   `json:"two_factor"`
}, name string) bool {
	for _, u := range users {
		if u.Username == name {
			return u.TwoFactor
		}
	}
	return false
}
