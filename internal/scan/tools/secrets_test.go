package tools

import "testing"

func findRule(ms []SecretMatch, rule string) (SecretMatch, bool) {
	for _, m := range ms {
		if m.Rule == rule {
			return m, true
		}
	}
	return SecretMatch{}, false
}

func TestScanSecrets(t *testing.T) {
	text := "line1\n" +
		"AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\n" +
		"aws_access_key_id = AKIAIOSFODNN7EXAMPLE\n" +
		"export GITHUB_TOKEN=ghp_0123456789abcdef0123456789abcdef0123\n" +
		"db_password: hunter2hunter\n" +
		"stripe = sk_live_abcdefghijklmnop\n" +
		"contact = jane.doe@realmail.net\n" +
		"-----BEGIN OPENSSH PRIVATE KEY-----\n"
	ms := ScanSecrets(text)

	for _, rule := range []string{"AWS secret access key", "AWS access key ID", "GitHub token",
		"Generic secret", "Stripe secret key", "Email address", "Private key"} {
		if _, ok := findRule(ms, rule); !ok {
			t.Errorf("expected a %q finding; got %+v", rule, ms)
		}
	}

	if m, _ := findRule(ms, "GitHub token"); m.Severity != "high" || m.Match == "ghp_0123456789abcdef0123456789abcdef0123" ||
		m.Value != "ghp_0123456789abcdef0123456789abcdef0123" {
		t.Errorf("github token should be high severity, redacted in Match but raw in Value: %+v", m)
	}
	if m, _ := findRule(ms, "Email address"); m.Match != "jane.doe@realmail.net" {
		t.Errorf("email should not be redacted: %+v", m)
	}
	if m, _ := findRule(ms, "Private key"); m.Line != 8 {
		t.Errorf("private key line = %d, want 8", m.Line)
	}
}

func TestScanSecretsIgnoresPlaceholders(t *testing.T) {
	text := "password = changeme\n" +
		"api_key = ${API_KEY}\n" +
		"secret = $MY_SECRET\n" +
		"token = your_token_here\n" +
		"password = \"example-password\"\n" +
		"password = ******\n" +
		"email = test@example.com\n" +
		"email = noreply@users.noreply.github.com\n"
	ms := ScanSecrets(text)
	if len(ms) != 0 {
		t.Fatalf("expected no findings for placeholders, got %+v", ms)
	}
}

func TestIsDotfilesRepo(t *testing.T) {
	cases := []struct {
		name, desc string
		topics     []string
		want       bool
	}{
		{"dotfiles", "", nil, true},
		{".dotfiles", "", nil, true},
		{"my-dotfiles", "", nil, true},
		{"nixos-config", "", nil, true},
		{"config", "my dotfiles", nil, true},
		{"setup", "", []string{"dotfiles", "zsh"}, true},
		{"website", "my blog", nil, false},
		{"project", "", []string{"golang"}, false},
	}
	for _, c := range cases {
		if got := isDotfilesRepo(c.name, c.desc, c.topics); got != c.want {
			t.Errorf("isDotfilesRepo(%q, %q, %v) = %v, want %v", c.name, c.desc, c.topics, got, c.want)
		}
	}
}

func TestFileWeight(t *testing.T) {
	if fileWeight("photo.png") != 0 {
		t.Error("binary files should be skipped")
	}
	if fileWeight(".config/.ssh/id_rsa") <= fileWeight(".bashrc") {
		t.Error("ssh keys should outrank shell rc files")
	}
	if fileWeight(".env") <= fileWeight("notes.txt") {
		t.Error(".env should outrank a plain text file")
	}
}
