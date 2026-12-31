package tools

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// Telegram reads the public web preview (t.me/s/<channel>) of channels and
// public groups (#84).
type Telegram struct {
	HTTP *httpx.Client
	Base string // defaults to https://t.me
}

// TelegramChannel is the channel header plus a page of messages.
type TelegramChannel struct {
	Username    string            `json:"username"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	AvatarURL   string            `json:"avatar_url"`
	Counters    map[string]string `json:"counters"`
	Messages    []TelegramMessage `json:"messages"`
	// Before is the cursor for the next (older) page; 0 when there is none.
	Before int `json:"before"`
}

// TelegramMessage is a single post.
type TelegramMessage struct {
	ID        int      `json:"id"`
	URL       string   `json:"url"`
	Author    string   `json:"author,omitempty"`
	Text      string   `json:"text"`
	Date      string   `json:"date"`
	Views     string   `json:"views,omitempty"`
	Photos    []string `json:"photos"`
	Forwarded string   `json:"forwarded,omitempty"`
}

var channelRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)
var bgURLRe = regexp.MustCompile(`url\('([^']+)'\)`)

// NormalizeChannel accepts "name", "@name" or a t.me URL.
func NormalizeChannel(in string) (string, bool) {
	s := strings.TrimSpace(in)
	s = strings.TrimPrefix(s, "@")
	for _, p := range []string{"https://", "http://", "t.me/s/", "t.me/", "telegram.me/"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.Split(strings.Split(s, "/")[0], "?")[0]
	return s, channelRe.MatchString(s)
}

// Channel fetches a page of messages. before=0 returns the newest messages.
func (t *Telegram) Channel(ctx context.Context, channel string, before int) (TelegramChannel, error) {
	name, ok := NormalizeChannel(channel)
	res := TelegramChannel{Username: name, Counters: map[string]string{}, Messages: []TelegramMessage{}}
	if !ok {
		return res, fmt.Errorf("invalid channel name")
	}
	base := t.Base
	if base == "" {
		base = "https://t.me"
	}
	u := base + "/s/" + url.PathEscape(name)
	if before > 0 {
		u += "?before=" + strconv.Itoa(before)
	}
	resp, err := t.HTTP.Get(ctx, u, nil)
	if err != nil {
		return res, err
	}
	if resp.StatusCode != 200 {
		return res, fmt.Errorf("telegram returned HTTP %d", resp.StatusCode)
	}
	// t.me/s/ redirects to t.me/<name> for private users and groups without a preview.
	if !strings.Contains(resp.FinalURL, "/s/") {
		return res, fmt.Errorf("no public message preview for %q (private group, user or bot)", name)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(resp.Body))
	if err != nil {
		return res, err
	}
	res.Title = strings.TrimSpace(doc.Find(".tgme_channel_info_header_title").First().Text())
	res.Description = textWithBreaks(doc.Find(".tgme_channel_info_description").First())
	res.AvatarURL = doc.Find(".tgme_page_photo_image img").First().AttrOr("src", "")
	doc.Find(".tgme_channel_info_counter").Each(func(_ int, s *goquery.Selection) {
		k := strings.TrimSpace(s.Find(".counter_type").Text())
		v := strings.TrimSpace(s.Find(".counter_value").Text())
		if k != "" {
			res.Counters[k] = v
		}
	})
	minID := 0
	doc.Find(".tgme_widget_message").Each(func(_ int, s *goquery.Selection) {
		post := s.AttrOr("data-post", "")
		_, idStr, _ := strings.Cut(post, "/")
		id, _ := strconv.Atoi(idStr)
		if id == 0 {
			return
		}
		if minID == 0 || id < minID {
			minID = id
		}
		m := TelegramMessage{
			ID:        id,
			URL:       base + "/" + post,
			Author:    strings.TrimSpace(s.Find(".tgme_widget_message_from_author").First().Text()),
			Text:      textWithBreaks(s.Find(".tgme_widget_message_text").First()),
			Date:      s.Find(".tgme_widget_message_date time").First().AttrOr("datetime", ""),
			Views:     strings.TrimSpace(s.Find(".tgme_widget_message_views").First().Text()),
			Forwarded: strings.TrimSpace(s.Find(".tgme_widget_message_forwarded_from_name").First().Text()),
			Photos:    []string{},
		}
		s.Find(".tgme_widget_message_photo_wrap").Each(func(_ int, p *goquery.Selection) {
			if mm := bgURLRe.FindStringSubmatch(p.AttrOr("style", "")); len(mm) == 2 {
				m.Photos = append(m.Photos, mm[1])
			}
		})
		res.Messages = append(res.Messages, m)
	})
	// Newest first.
	for i, j := 0, len(res.Messages)-1; i < j; i, j = i+1, j-1 {
		res.Messages[i], res.Messages[j] = res.Messages[j], res.Messages[i]
	}
	if minID > 1 {
		res.Before = minID
	}
	return res, nil
}

func textWithBreaks(s *goquery.Selection) string {
	if s.Length() == 0 {
		return ""
	}
	s = s.Clone()
	s.Find("br").ReplaceWithHtml("\n")
	return strings.TrimSpace(s.Text())
}
