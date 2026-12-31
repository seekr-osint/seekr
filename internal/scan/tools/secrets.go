package tools

import (
	"regexp"
	"strconv"
	"strings"
)

// SecretMatch is a potentially sensitive value found in a piece of text:
// a credential someone committed, or personal data such as an email address.
// Match is redacted for secrets, so it is safe to display. Value is the raw
// matched text, for saving the finding as evidence.
type SecretMatch struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // high, medium, low
	Line     int    `json:"line"`
	Match    string `json:"match"`
	Value    string `json:"value"`
}

type secretRule struct {
	name     string
	severity string
	re       *regexp.Regexp
	// group is the capture group holding the sensitive value (0 = whole match).
	group int
	// redact masks the value before it is shown.
	redact bool
	// skip, when set, drops a match whose value is a placeholder or a
	// variable reference rather than a real secret.
	skip func(string) bool
}

// secretRules are ordered most-specific first so a value matched by a tight
// rule (e.g. an AWS secret key) is not also reported by the generic one.
var secretRules = []secretRule{
	{name: "Private key", severity: "high", redact: false,
		re: regexp.MustCompile(`(?i)-----BEGIN (?:RSA |OPENSSH |EC |DSA |PGP |ENCRYPTED )?PRIVATE KEY-----`)},
	{name: "AWS secret access key", severity: "high", group: 1, redact: true,
		re: regexp.MustCompile(`(?i)aws_secret_access_key["' ]*[:=]["' ]*([A-Za-z0-9/+]{40})`)},
	{name: "AWS access key ID", severity: "high", redact: true,
		re: regexp.MustCompile(`\b(?:AKIA|ASIA|AGPA|AIDA)[0-9A-Z]{16}\b`)},
	{name: "GitHub token", severity: "high", redact: true,
		re: regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,255}\b`)},
	{name: "Slack token", severity: "high", redact: true,
		re: regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`)},
	{name: "Google API key", severity: "high", redact: true,
		re: regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}\b`)},
	{name: "Stripe secret key", severity: "high", redact: true,
		re: regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[0-9A-Za-z]{10,}\b`)},
	{name: "Generic secret", severity: "medium", group: 1, redact: true, skip: isPlaceholderSecret,
		re: regexp.MustCompile(`(?i)(?:api[_-]?key|secret[_-]?key|access[_-]?token|auth[_-]?token|client[_-]?secret|secret|passphrase|password|passwd|token)\b["' ]*[:=]["' ]*([^\s"'#$]{6,})`)},
	{name: "Email address", severity: "low", redact: false, skip: isNoiseEmail,
		re: regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9][A-Za-z0-9.\-]*\.[A-Za-z]{2,}`)},
}

// ScanSecrets looks through text for committed credentials and personal data.
// The same value on the same line is reported once, by the most specific rule.
func ScanSecrets(text string) []SecretMatch {
	var out []SecretMatch
	seen := map[string]bool{}
	for _, rule := range secretRules {
		for _, m := range rule.re.FindAllStringSubmatchIndex(text, -1) {
			s, e := m[0], m[1]
			if rule.group > 0 && 2*rule.group+1 < len(m) && m[2*rule.group] >= 0 {
				s, e = m[2*rule.group], m[2*rule.group+1]
			}
			val := text[s:e]
			if rule.skip != nil && rule.skip(val) {
				continue
			}
			line := 1 + strings.Count(text[:m[0]], "\n")
			key := strconv.Itoa(line) + "|" + val
			if seen[key] {
				continue
			}
			seen[key] = true
			display := val
			if rule.redact {
				display = redactSecret(val)
			}
			out = append(out, SecretMatch{Rule: rule.name, Severity: rule.severity, Line: line, Match: display, Value: val})
		}
	}
	return out
}

// redactSecret keeps a short recognizable prefix and hides the rest, so a
// finding is useful without re-leaking the credential.
func redactSecret(s string) string {
	r := []rune(s)
	keep := 4
	if len(r) <= 8 {
		keep = 2
	}
	if len(r) <= keep {
		return strings.Repeat("•", len(r))
	}
	return string(r[:keep]) + "…" + strings.Repeat("•", min(len(r)-keep, 6))
}

var placeholderValues = map[string]bool{
	"true": true, "false": true, "null": true, "none": true, "nil": true,
	"changeme": true, "change_me": true, "password": true, "secret": true,
	"token": true, "example": true, "placeholder": true, "redacted": true,
	"todo": true, "fixme": true, "undefined": true, "test": true, "foobar": true,
}

// isPlaceholderSecret drops obvious non-secrets: variable references, empty or
// templated values, and common filler text.
func isPlaceholderSecret(v string) bool {
	v = strings.Trim(v, `"'`)
	if v == "" {
		return true
	}
	// Variable references and shell/template expansions resolve elsewhere.
	if strings.ContainsAny(v, "${}%") || strings.HasPrefix(v, "$") {
		return true
	}
	lv := strings.ToLower(v)
	if placeholderValues[lv] {
		return true
	}
	if strings.Contains(lv, "example") || strings.Contains(lv, "your_") ||
		strings.Contains(lv, "your-") || strings.Contains(lv, "xxx") ||
		strings.Contains(lv, "placeholder") || strings.Contains(lv, "<") {
		return true
	}
	// All one repeated character, e.g. "******" or "......".
	if strings.Count(v, string(v[0])) == len(v) {
		return true
	}
	return false
}

// isNoiseEmail drops addresses that are not personal data worth surfacing.
func isNoiseEmail(v string) bool {
	lv := strings.ToLower(v)
	for _, s := range []string{"example.com", "example.org", "example.net",
		"users.noreply.github.com", "noreply.github.com", "localhost",
		"email.com", "domain.com", "test.com", "sentry.io"} {
		if strings.HasSuffix(lv, s) {
			return true
		}
	}
	return false
}
