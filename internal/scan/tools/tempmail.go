package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// TempMail is a disposable inbox backed by the free mail.tm API (#184).
type TempMail struct {
	HTTP *httpx.Client
	API  string // defaults to https://api.mail.tm
}

// Mailbox credentials. The token authenticates later requests.
type Mailbox struct {
	Address  string `json:"address"`
	Password string `json:"password"`
	Token    string `json:"token"`
}

// MailSummary is an inbox entry.
type MailSummary struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	FromName  string `json:"from_name"`
	Subject   string `json:"subject"`
	Intro     string `json:"intro"`
	Seen      bool   `json:"seen"`
	CreatedAt string `json:"created_at"`
}

// Mail is a full message.
type Mail struct {
	MailSummary
	To   []string `json:"to"`
	Text string   `json:"text"`
	HTML []string `json:"html"`
}

func (t *TempMail) api() string {
	if t.API != "" {
		return t.API
	}
	return "https://api.mail.tm"
}

func (t *TempMail) send(ctx context.Context, method, path, token string, body any, out any) error {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, t.api()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode == 401 {
		return fmt.Errorf("mailbox token expired or invalid")
	}
	if resp.StatusCode == 429 {
		return fmt.Errorf("mail.tm rate limit reached, try again in a moment")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("mail.tm returned HTTP %d", resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(resp.Body, out)
	}
	return nil
}

// Create registers a new random mailbox and logs in.
func (t *TempMail) Create(ctx context.Context) (Mailbox, error) {
	var domains []struct {
		Domain   string `json:"domain"`
		IsActive bool   `json:"isActive"`
	}
	var raw json.RawMessage
	if err := t.send(ctx, "GET", "/domains", "", nil, &raw); err != nil {
		return Mailbox{}, err
	}
	if err := members(raw, &domains); err != nil {
		return Mailbox{}, err
	}
	domain := ""
	for _, d := range domains {
		if d.IsActive {
			domain = d.Domain
			break
		}
	}
	if domain == "" {
		return Mailbox{}, fmt.Errorf("no mail.tm domain available")
	}
	id := NewIdentity("", "")
	mb := Mailbox{Address: id.Usernames[1] + fmt.Sprint(randInt(1000)) + "@" + domain, Password: password(24)}
	if err := t.send(ctx, "POST", "/accounts", "", map[string]string{"address": mb.Address, "password": mb.Password}, nil); err != nil {
		return Mailbox{}, err
	}
	tok, err := t.Login(ctx, mb.Address, mb.Password)
	mb.Token = tok
	return mb, err
}

// Login returns a fresh token for an existing mailbox.
func (t *TempMail) Login(ctx context.Context, address, pw string) (string, error) {
	var tok struct {
		Token string `json:"token"`
	}
	err := t.send(ctx, "POST", "/token", "", map[string]string{"address": address, "password": pw}, &tok)
	return tok.Token, err
}

type mailTMMessage struct {
	ID   string `json:"id"`
	From struct {
		Address string `json:"address"`
		Name    string `json:"name"`
	} `json:"from"`
	To []struct {
		Address string `json:"address"`
	} `json:"to"`
	Subject   string   `json:"subject"`
	Intro     string   `json:"intro"`
	Seen      bool     `json:"seen"`
	CreatedAt string   `json:"createdAt"`
	Text      string   `json:"text"`
	HTML      []string `json:"html"`
}

func (m mailTMMessage) summary() MailSummary {
	return MailSummary{ID: m.ID, From: m.From.Address, FromName: m.From.Name, Subject: m.Subject,
		Intro: m.Intro, Seen: m.Seen, CreatedAt: m.CreatedAt}
}

// Messages lists the inbox.
func (t *TempMail) Messages(ctx context.Context, token string) ([]MailSummary, error) {
	var raw json.RawMessage
	if err := t.send(ctx, "GET", "/messages", token, nil, &raw); err != nil {
		return nil, err
	}
	var list []mailTMMessage
	if err := members(raw, &list); err != nil {
		return nil, err
	}
	out := []MailSummary{}
	for _, m := range list {
		out = append(out, m.summary())
	}
	return out, nil
}

// Message returns one message.
func (t *TempMail) Message(ctx context.Context, token, id string) (Mail, error) {
	var m mailTMMessage
	if err := t.send(ctx, "GET", "/messages/"+url.PathEscape(id), token, nil, &m); err != nil {
		return Mail{}, err
	}
	out := Mail{MailSummary: m.summary(), Text: m.Text, HTML: m.HTML, To: []string{}}
	for _, to := range m.To {
		out.To = append(out.To, to.Address)
	}
	return out, nil
}

// members decodes a mail.tm collection. Depending on the Accept header and
// API version it is a plain JSON array or a JSON-LD object with the items
// in "hydra:member" (or "member").
func members(raw json.RawMessage, out any) error {
	if err := json.Unmarshal(raw, out); err == nil {
		return nil
	}
	var wrapped struct {
		Hydra  json.RawMessage `json:"hydra:member"`
		Member json.RawMessage `json:"member"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return fmt.Errorf("unexpected mail.tm response")
	}
	list := wrapped.Hydra
	if len(list) == 0 {
		list = wrapped.Member
	}
	if len(list) == 0 {
		return fmt.Errorf("unexpected mail.tm response")
	}
	return json.Unmarshal(list, out)
}
