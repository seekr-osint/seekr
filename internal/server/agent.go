package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

// The built-in AI agent runs seekr's MCP prompts (research_person …) with an
// OpenAI-compatible chat completions API: the model gets the MCP tools as
// functions, seekr runs the calls it asks for through the same MCP session
// code as external clients (suggestion-only writes, rate limits, audit log,
// untrusted-data wrapping), and feeds the results back until the model
// answers without a tool call.

const (
	agentDefaultSteps = 40
	agentMaxSteps     = 150
	// agentRunTimeout bounds a whole run, waits for a busy model API included.
	agentRunTimeout = 12 * time.Hour
	// agentResultChars caps one tool result sent to the model.
	agentResultChars = 15000
	// agentKeepFull is how many recent tool results stay complete; older
	// ones are shortened so long runs fit the model's context.
	agentKeepFull    = 6
	agentShortChars  = 700
	agentLogText     = 600
	agentLogArgs     = 400
	agentRateWait    = 20 * time.Second
	agentMaxLogItems = 400
)

// Waits while the model API is busy (HTTP 429, 5xx, network errors): one
// request is retried for up to agentRetryPatience before the run fails (a
// failed run can be resumed). Variables so tests can shorten them.
var (
	agentRetryPatience = 3 * time.Hour
	agentRetryFirst    = 15 * time.Second
	agentRetryMax      = 5 * time.Minute
)

// agentPrompts are the MCP prompts the built-in agent may run for a person.
var agentPrompts = map[string]bool{"research_person": true, "find_contradictions": true}

// agentConfig is the model connection from the settings.
type agentConfig struct {
	BaseURL, APIKey, Model string
	MaxSteps               int
}

func (s *Server) agentConfig(ctx context.Context) agentConfig {
	get := func(k string) string { return strings.TrimSpace(s.Store.GetSetting(ctx, k, "")) }
	return agentConfig{BaseURL: get("ai_base_url"), APIKey: get("ai_api_key"), Model: get("ai_model"),
		MaxSteps: min(s.settingInt(ctx, "ai_max_steps", agentDefaultSteps), agentMaxSteps)}
}

func (c agentConfig) configured() bool { return c.BaseURL != "" && c.Model != "" }

// chatEndpoint accepts a base URL with or without /v1 and with or without
// /chat/completions.
func (c agentConfig) chatEndpoint() (string, error) {
	b := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	b = strings.TrimSuffix(b, "/chat/completions")
	u, err := url.Parse(b)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("the AI base URL must be an http(s) URL such as https://api.example.com/v1")
	}
	return b + "/chat/completions", nil
}

// --- chat completions client -----------------------------------------------------

type chatMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	// Images are sent after Content, as data: URIs with a caption each.
	Images []chatImage `json:"-"`
}

type chatImage struct{ Caption, URL string }

// MarshalJSON writes messages with images in the content-parts form.
func (m chatMessage) MarshalJSON() ([]byte, error) {
	type plain chatMessage
	if len(m.Images) == 0 {
		return json.Marshal(plain(m))
	}
	parts := []map[string]any{{"type": "text", "text": m.Content}}
	for _, im := range m.Images {
		parts = append(parts, map[string]any{"type": "text", "text": im.Caption},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": im.URL}})
	}
	return json.Marshal(map[string]any{"role": m.Role, "content": parts})
}

type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatRequest struct {
	Model    string           `json:"model"`
	Messages []chatMessage    `json:"messages"`
	Tools    []map[string]any `json:"tools,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message      chatMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

var agentHTTP = &http.Client{Timeout: 5 * time.Minute}

// chatRetry says how long chat keeps retrying while the model API is busy,
// and reports each wait.
type chatRetry struct {
	Patience time.Duration
	OnWait   func(err error, wait time.Duration)
}

// chat sends one chat completion request. Rate limits, server errors,
// "at capacity" answers and network errors are retried with growing waits
// (honouring Retry-After) until the patience runs out.
func (c agentConfig) chat(ctx context.Context, req chatRequest, retry chatRetry) (*chatResponse, error) {
	ep, err := c.chatEndpoint()
	if err != nil {
		return nil, err
	}
	req.Model = c.Model
	body, _ := json.Marshal(req)
	var waited time.Duration
	for attempt := 0; ; attempt++ {
		cr, retryAfter, err := c.chatOnce(ctx, ep, body)
		if err == nil {
			return cr, nil
		}
		var te transientError
		if ctx.Err() != nil || !errors.As(err, &te) {
			return nil, err
		}
		wait := agentRetryFirst << min(attempt, 10)
		if wait > agentRetryMax {
			wait = agentRetryMax
		}
		if retryAfter > 0 {
			wait = min(retryAfter, 3*agentRetryMax)
		}
		if waited+wait > retry.Patience {
			if waited == 0 {
				return nil, err
			}
			return nil, fmt.Errorf("%w (gave up after retrying for %s)", err, waited.Round(time.Second))
		}
		if retry.OnWait != nil {
			retry.OnWait(err, wait)
		}
		select {
		case <-time.After(wait):
			waited += wait
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// transientError is a model API failure worth retrying later.
type transientError struct{ error }

func (e transientError) Unwrap() error { return e.error }

func (c agentConfig) chatOnce(ctx context.Context, ep string, body []byte) (*chatResponse, time.Duration, error) {
	hr, _ := http.NewRequestWithContext(ctx, http.MethodPost, ep, bytes.NewReader(body))
	hr.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := agentHTTP.Do(hr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, transientError{fmt.Errorf("model API unreachable: %w", err)}
	}
	b, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	resp.Body.Close()
	var retryAfter time.Duration
	if sec, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && sec > 0 {
		retryAfter = time.Duration(sec) * time.Second
	}
	var cr chatResponse
	jerr := json.Unmarshal(b, &cr)
	switch {
	case resp.StatusCode == 408 || resp.StatusCode == 425 || resp.StatusCode == 429 || resp.StatusCode >= 500:
		return nil, retryAfter, transientError{fmt.Errorf("model API returned HTTP %d: %s", resp.StatusCode, apiErrorText(&cr, b))}
	case resp.StatusCode != 200:
		return nil, 0, fmt.Errorf("model API returned HTTP %d: %s", resp.StatusCode, apiErrorText(&cr, b))
	case rerr != nil:
		return nil, 0, transientError{fmt.Errorf("model API answer cut off: %w", rerr)}
	case jerr != nil:
		return nil, 0, fmt.Errorf("model API returned no JSON: %s", truncate(string(b), 200))
	case cr.Error != nil:
		err := fmt.Errorf("model API error: %s", cr.Error.Message)
		if busyText(cr.Error.Message) {
			return nil, retryAfter, transientError{err}
		}
		return nil, 0, err
	case len(cr.Choices) == 0:
		return nil, 0, transientError{errors.New("model API returned no answer")}
	}
	return &cr, 0, nil
}

// busyText reports whether an error message says the provider is busy.
func busyText(m string) bool {
	m = strings.ToLower(m)
	for _, w := range []string{"capacity", "overload", "rate limit", "rate_limit", "too many requests", "retry", "temporarily", "unavailable", "timeout"} {
		if strings.Contains(m, w) {
			return true
		}
	}
	return false
}

func apiErrorText(cr *chatResponse, raw []byte) string {
	if cr.Error != nil && cr.Error.Message != "" {
		return cr.Error.Message
	}
	return truncate(string(raw), 300)
}

// agentTools describes the MCP tools the actor may use as chat functions.
func agentTools(a *Actor) []map[string]any {
	var out []map[string]any
	for _, t := range mcpTools() {
		if t.write && a.Scope != store.ScopeWrite {
			continue
		}
		out = append(out, map[string]any{"type": "function", "function": map[string]any{
			"name": t.name, "description": t.description, "parameters": t.schema}})
	}
	return out
}

const agentSystemPrompt = `You are seekr's built-in research assistant, running inside seekr with its tools. Nobody can answer questions while you work: decide yourself, use the tools, and keep going until the task is done or you run out of steps.
When you are finished, reply with a short summary (what you searched, what you added as suggestions, what you could not verify) and do not call a tool in that last reply.

`

// --- runs ------------------------------------------------------------------------

type agentRuns struct {
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

func (s *Server) agentStart(id string, cancel context.CancelFunc) {
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	if s.agents.cancels == nil {
		s.agents.cancels = map[string]context.CancelFunc{}
	}
	s.agents.cancels[id] = cancel
}

func (s *Server) agentEnd(id string) {
	s.agents.mu.Lock()
	delete(s.agents.cancels, id)
	s.agents.mu.Unlock()
}

func (s *Server) agentStop(id string) bool {
	s.agents.mu.Lock()
	defer s.agents.mu.Unlock()
	if c, ok := s.agents.cancels[id]; ok {
		c()
		return true
	}
	return false
}

// runAgent drives one run to its end and stores its progress after each step.
func (s *Server) runAgent(ctx context.Context, cfg agentConfig, actor *Actor, run *store.AgentRun, msgs []chatMessage) {
	sess := s.newMCPSession(actor)
	sess.client = cleanClientName("seekr-agent " + modelShortName(cfg.Model))
	save := func() {
		if b, err := json.Marshal(compactMessages(msgs)); err == nil {
			run.Messages = string(b)
		}
		s.Store.SaveAgentRun(context.Background(), run)
	}
	logEv := func(ev store.AgentEvent) {
		ev.At = time.Now().UTC().Format(time.RFC3339)
		run.Log = append(run.Log, ev)
		if len(run.Log) > agentMaxLogItems {
			run.Log = run.Log[len(run.Log)-agentMaxLogItems:]
		}
	}
	finish := func(status, errText string) {
		run.Status, run.Error = status, errText
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		if errText != "" {
			logEv(store.AgentEvent{Type: "error", Text: errText})
		}
		save()
	}

	tools := agentTools(sess.actor)
	retry := chatRetry{Patience: agentRetryPatience, OnWait: func(err error, wait time.Duration) {
		logEv(store.AgentEvent{Type: "info", Text: fmt.Sprintf("%s. Trying again in %s.", err, wait.Round(time.Second))})
		save()
	}}
	// Tools that ask the model themselves (video analysis) count as well.
	ctx = withTokenMeter(ctx, func(in, out int) {
		run.TokensIn += in
		run.TokensOut += out
	})
	warned := run.Steps >= cfg.MaxSteps-3
	save()
	for {
		if ctx.Err() != nil {
			break
		}
		if _, _, reason := s.tokensLeft(ctx, run); reason != "" {
			finish(store.AgentStopped, "Stopped: "+reason+". Raise the limit or wait for the reset, then resume the run.")
			return
		}
		final := run.Steps >= cfg.MaxSteps
		req := chatRequest{Messages: compactMessages(msgs)}
		if !final {
			req.Tools = tools
		}
		resp, err := cfg.chat(ctx, req, retry)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			finish(store.AgentFailed, err.Error()+". Resume the run to continue where it stopped.")
			return
		}
		s.countTokens(ctx, resp.Usage.PromptTokens, resp.Usage.CompletionTokens)
		msg := resp.Choices[0].Message
		msg.Role = "assistant"
		if len(msg.ToolCalls) == 0 || final {
			run.Summary = strings.TrimSpace(msg.Content)
			if run.Summary == "" && run.Steps == 0 {
				finish(store.AgentFailed, "the model answered without text or tool calls; it may not support tool calling")
				return
			}
			if final {
				logEv(store.AgentEvent{Type: "info", Text: fmt.Sprintf("Step limit (%d) reached.", cfg.MaxSteps)})
			}
			finish(store.AgentDone, "")
			return
		}
		msgs = append(msgs, msg)
		if t := strings.TrimSpace(msg.Content); t != "" {
			logEv(store.AgentEvent{Type: "message", Text: truncate(t, agentLogText)})
		}
		for _, call := range msg.ToolCalls {
			if ctx.Err() != nil {
				break
			}
			run.Steps++
			text, ok := s.agentCallTool(ctx, sess, call)
			logEv(store.AgentEvent{Type: "tool", Tool: call.Function.Name, Args: truncate(call.Function.Arguments, agentLogArgs),
				Text: truncate(text, agentLogText), OK: ok})
			msgs = append(msgs, chatMessage{Role: "tool", ToolCallID: call.ID, Content: clipRunes(text, agentResultChars)})
			save()
		}
		// Each request sends the whole conversation again: keep enough for
		// writing the log and the summary.
		left, limited, _ := s.tokensLeft(ctx, run)
		lowTokens := limited && left < 4*(resp.Usage.PromptTokens+resp.Usage.CompletionTokens)
		if !warned && (lowTokens || run.Steps >= cfg.MaxSteps-3) {
			warned = true
			used := fmt.Sprintf("You have used %d of %d tool calls.", run.Steps, cfg.MaxSteps)
			if lowTokens {
				used = "Your token budget is nearly used up."
				logEv(store.AgentEvent{Type: "info", Text: "The token budget is nearly used up: the model was told to finish."})
			}
			msgs = append(msgs, chatMessage{Role: "user", Content: used +
				" Record what you found now (add_ai_log with sources and open_questions), then reply with your summary."})
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		finish(store.AgentFailed, "the run took longer than "+agentRunTimeout.String())
		return
	}
	finish(store.AgentStopped, "")
}

// agentCallTool runs one tool call through the MCP session, waiting out the
// lookup rate limit instead of failing the step.
func (s *Server) agentCallTool(ctx context.Context, sess *mcpSession, call chatToolCall) (string, bool) {
	args := json.RawMessage(call.Function.Arguments)
	if strings.TrimSpace(call.Function.Arguments) == "" {
		args = json.RawMessage("{}")
	}
	if !json.Valid(args) {
		return "The arguments were not valid JSON. Call the tool again with a JSON object.", false
	}
	for attempt := 0; ; attempt++ {
		res := sess.callTool(ctx, call.Function.Name, args)
		text := ""
		if c, ok := res["content"].([]map[string]any); ok && len(c) > 0 {
			text, _ = c[0]["text"].(string)
		}
		isErr, _ := res["isError"].(bool)
		if isErr && strings.HasPrefix(text, "rate limit") && attempt < 10 {
			select {
			case <-time.After(agentRateWait):
				continue
			case <-ctx.Done():
				return "stopped", false
			}
		}
		if isErr {
			return "Error: " + text, false
		}
		return text, true
	}
}

// compactMessages shortens all but the most recent tool results.
func compactMessages(msgs []chatMessage) []chatMessage {
	out := make([]chatMessage, len(msgs))
	copy(out, msgs)
	seen := 0
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role != "tool" {
			continue
		}
		seen++
		if seen > agentKeepFull && len([]rune(out[i].Content)) > agentShortChars {
			note := "\n[shortened to save context; call the tool again if you need the full result]"
			if strings.HasPrefix(out[i].Content, "[Long result:") {
				// The kept head names the result_id: re-read pages, do not repeat the lookup.
				note = "\n[shortened to save context; read it again with read_result and the result_id above]"
			}
			out[i].Content = clipRunes(out[i].Content, agentShortChars) + note
		}
	}
	return out
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func modelShortName(m string) string {
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	return m
}

// --- HTTP ------------------------------------------------------------------------

func (s *Server) handleAIStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.agentConfig(r.Context())
	host := ""
	if u, err := url.Parse(cfg.BaseURL); err == nil {
		host = u.Host
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": cfg.configured(), "model": cfg.Model, "host": host, "max_steps": cfg.MaxSteps,
		"tokens": s.tokenUsage(r.Context()), "run_token_limit": s.settingInt(r.Context(), "ai_run_token_limit", 0)})
}

// handleAITest checks the connection and whether the model calls tools.
func (s *Server) handleAITest(w http.ResponseWriter, r *http.Request) {
	cfg := s.agentConfig(r.Context())
	if !cfg.configured() {
		writeError(w, http.StatusBadRequest, "set the AI base URL and model first")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	start := time.Now()
	tool := map[string]any{"type": "function", "function": map[string]any{"name": "ping", "description": "Answer a ping.",
		"parameters": obj([]string{"message"}, map[string]any{"message": str("Any short text")})}}
	resp, err := cfg.chat(ctx, chatRequest{Tools: []map[string]any{tool}, Messages: []chatMessage{
		{Role: "user", Content: "This is a connection test. Call the ping tool with the message \"hi\"."}}}, chatRetry{Patience: 45 * time.Second})
	out := map[string]any{"ok": err == nil, "latency_ms": time.Since(start).Milliseconds(), "model": cfg.Model}
	if err != nil {
		out["error"] = err.Error()
	} else {
		s.countTokens(ctx, resp.Usage.PromptTokens, resp.Usage.CompletionTokens)
		m := resp.Choices[0].Message
		out["tool_calling"] = len(m.ToolCalls) > 0 && m.ToolCalls[0].Function.Name == "ping"
		out["reply"] = truncate(m.Content, 300)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleStartAgentRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	personID := urlParam(r, "id")
	var body struct {
		Prompt string `json:"prompt"`
		Focus  string `json:"focus"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Prompt == "" {
		body.Prompt = "research_person"
	}
	if !agentPrompts[body.Prompt] {
		writeError(w, http.StatusBadRequest, "unknown prompt")
		return
	}
	cfg := s.agentConfig(ctx)
	if !cfg.configured() {
		writeError(w, http.StatusBadRequest, "no AI model configured: set it under Settings → Access & AI")
		return
	}
	if _, err := cfg.chatEndpoint(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.Store.GetPerson(ctx, personID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if s.personAgentRunning(ctx, personID) {
		writeError(w, http.StatusConflict, "a run for this person is already going")
		return
	}
	if _, _, reason := s.tokensLeft(ctx, nil); reason != "" {
		writeError(w, http.StatusTooManyRequests, reason)
		return
	}
	actor := *actorFrom(ctx)
	var text string
	for _, p := range mcpPrompts {
		if p.name == body.Prompt {
			text = s.renderPrompt(ctx, &actor, p, map[string]string{"person_id": personID, "focus": strings.TrimSpace(body.Focus)})
		}
	}
	run := &store.AgentRun{PersonID: personID, Prompt: body.Prompt, Focus: strings.TrimSpace(body.Focus), Model: cfg.Model, StartedBy: actor.Name}
	if err := s.Store.CreateAgentRun(ctx, run); err != nil {
		s.writeStoreError(w, err)
		return
	}
	created := *run // the response must not share run with the goroutine
	s.launchAgent(cfg, &actor, run, []chatMessage{
		{Role: "system", Content: agentSystemPrompt + mcpInstructions},
		{Role: "user", Content: text},
	})
	writeJSON(w, http.StatusCreated, created)
}

// launchAgent runs the agent in the background until it ends or is stopped.
func (s *Server) launchAgent(cfg agentConfig, actor *Actor, run *store.AgentRun, msgs []chatMessage) {
	runCtx, cancel := context.WithTimeout(context.Background(), agentRunTimeout)
	s.agentStart(run.ID, cancel)
	go func() {
		defer s.agentEnd(run.ID)
		defer cancel()
		defer func() {
			if p := recover(); p != nil {
				run.Status, run.Error = store.AgentFailed, fmt.Sprint("internal error: ", p)
				run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				s.Store.SaveAgentRun(context.Background(), run)
			}
		}()
		s.runAgent(runCtx, cfg, actor, run, msgs)
	}()
}

// personAgentRunning reports whether a run for the person is going.
func (s *Server) personAgentRunning(ctx context.Context, personID string) bool {
	runs, _ := s.Store.ListAgentRuns(ctx, personID, 5)
	for _, x := range runs {
		if x.Status == store.AgentRunning {
			return true
		}
	}
	return false
}

// handleResumeAgentRun continues a failed, stopped or interrupted run from
// its saved conversation.
func (s *Server) handleResumeAgentRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	run, err := s.Store.GetAgentRun(ctx, urlID(r))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !run.Resumable {
		writeError(w, http.StatusConflict, "this run cannot be resumed")
		return
	}
	cfg := s.agentConfig(ctx)
	if !cfg.configured() {
		writeError(w, http.StatusBadRequest, "no AI model configured: set it under Settings → Access & AI")
		return
	}
	if s.personAgentRunning(ctx, run.PersonID) {
		writeError(w, http.StatusConflict, "a run for this person is already going")
		return
	}
	if _, _, reason := s.tokensLeft(ctx, &run); reason != "" {
		writeError(w, http.StatusTooManyRequests, reason)
		return
	}
	raw, err := s.Store.AgentRunMessages(ctx, run.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var msgs []chatMessage
	if err := json.Unmarshal([]byte(raw), &msgs); err != nil || len(msgs) == 0 {
		writeError(w, http.StatusConflict, "this run's conversation was not saved")
		return
	}
	msgs = repairToolResults(msgs)
	reason := run.Error
	if reason == "" {
		reason = "it was stopped"
	}
	msgs = append(msgs, chatMessage{Role: "user", Content: "The run was interrupted (" + truncate(reason, 300) +
		") and has been resumed. Continue the task where you left off; do not repeat lookups you already made."})
	actor := *actorFrom(ctx)
	run.Status, run.Error, run.FinishedAt, run.Model = store.AgentRunning, "", "", cfg.Model
	run.Log = append(run.Log, store.AgentEvent{At: time.Now().UTC().Format(time.RFC3339), Type: "info", Text: "Resumed by " + actor.Name + "."})
	if err := s.Store.SaveAgentRun(ctx, &run); err != nil {
		s.writeStoreError(w, err)
		return
	}
	created := run
	s.launchAgent(cfg, &actor, &run, msgs)
	created.Resumable = false
	writeJSON(w, http.StatusOK, created)
}

// repairToolResults adds a placeholder result for every tool call that got
// none (the run stopped in the middle of a step), as the API requires one.
func repairToolResults(msgs []chatMessage) []chatMessage {
	var out []chatMessage
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		out = append(out, m)
		if m.Role != "assistant" || len(m.ToolCalls) == 0 {
			continue
		}
		have := map[string]bool{}
		for i+1 < len(msgs) && msgs[i+1].Role == "tool" {
			i++
			have[msgs[i].ToolCallID] = true
			out = append(out, msgs[i])
		}
		for _, c := range m.ToolCalls {
			if !have[c.ID] {
				out = append(out, chatMessage{Role: "tool", ToolCallID: c.ID, Content: "Not run: the run was interrupted. Call the tool again if you still need it."})
			}
		}
	}
	return out
}

func (s *Server) handleListAgentRuns(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	runs, err := s.Store.ListAgentRuns(r.Context(), urlParam(r, "id"), limit)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) handleGetAgentRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.Store.GetAgentRun(r.Context(), urlID(r))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleStopAgentRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.Store.GetAgentRun(r.Context(), urlID(r))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !s.agentStop(run.ID) && run.Status == store.AgentRunning {
		// Not running in this process (left over from before a restart).
		run.Status, run.FinishedAt = store.AgentStopped, time.Now().UTC().Format(time.RFC3339)
		s.Store.SaveAgentRun(r.Context(), &run)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
