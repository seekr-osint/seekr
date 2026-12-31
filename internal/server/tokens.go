package server

import (
	"context"
	"fmt"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

// The token budget limits what the built-in AI may use: per run
// (ai_run_token_limit) and per day, week or month over all runs
// (ai_token_limit, ai_token_period). Limits are checked before each request
// to the model, so the last request can go over them by its own size.

type tokenMeterKey struct{}

// withTokenMeter returns a context whose model requests are also reported
// to add, so a run counts the tokens its tools use.
func withTokenMeter(ctx context.Context, add func(in, out int)) context.Context {
	return context.WithValue(ctx, tokenMeterKey{}, add)
}

// countTokens adds a model request to the period's usage and to the run it
// belongs to.
func (s *Server) countTokens(ctx context.Context, in, out int) {
	if add, ok := ctx.Value(tokenMeterKey{}).(func(in, out int)); ok {
		add(in, out)
	}
	if in+out <= 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	s.searchQuotaMu.Lock()
	defer s.searchQuotaMu.Unlock()
	now := time.Now()
	u := s.searchUsage(ctx, "", "ai_token", now)
	start, _ := periodBounds(now, u.Period)
	s.Store.SetSetting(ctx, "ai_token_usage", fmt.Sprintf("%d %d", start.Unix(), u.Used+in+out))
}

// tokenUsage returns the tokens used in the current period and the limit.
func (s *Server) tokenUsage(ctx context.Context) SearchUsage {
	s.searchQuotaMu.Lock()
	defer s.searchQuotaMu.Unlock()
	return s.searchUsage(ctx, "AI tokens", "ai_token", time.Now())
}

// tokensLeft returns how many tokens may still be used, for a run when one
// is given, and why there are none left. limited is false without limits.
func (s *Server) tokensLeft(ctx context.Context, run *store.AgentRun) (left int, limited bool, reason string) {
	if u := s.tokenUsage(ctx); u.Limit > 0 {
		left, limited = max(0, u.Limit-u.Used), true
		if left == 0 {
			reason = fmt.Sprintf("the AI token limit is used up: %d of %d this %s, resets %s", u.Used, u.Limit, u.Period, u.Resets.Format("2006-01-02 15:04"))
		}
	}
	if perRun := s.settingInt(ctx, "ai_run_token_limit", 0); perRun > 0 && run != nil {
		used := run.TokensIn + run.TokensOut
		if l := max(0, perRun-used); !limited || l < left {
			left, limited = l, true
			if l == 0 {
				reason = fmt.Sprintf("the run used up its token limit: %d of %d", used, perRun)
			}
		}
	}
	return left, limited, reason
}
