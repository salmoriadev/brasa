package propose

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/salmoriadev/brasa/internal/verify"
)

// Defaults of GeminiConfig, read on 2026-12-27.
//
// The model is on the free tier: https://aistudio.google.com/docs/pricing. The
// prices are the paid ones that start on 2027-01-01. Until then the page charges
// half, so the costs recorded before that date are too high, never too low.
const (
	DefaultGeminiModel         = "gemini-3.8-flash"
	DefaultGeminiInputPrice    = 1.50
	DefaultGeminiOutputPrice   = 7.50
	DefaultGeminiThinkingLevel = "LOW"
	DefaultGeminiBaseURL       = "https://generativelanguage.googleapis.com"
	DefaultGeminiMaxOutput     = 8192
	DefaultGeminiMaxAttempts   = 3
	DefaultGeminiTimeout       = 2 * time.Minute
)

const (
	// maxResponseBytes is the largest response that is read.
	maxResponseBytes = 1 << 20
	// maxWait is the longest pause before trying again. When the provider asks
	// for more, there is no other attempt.
	maxWait = 30 * time.Second
	// firstWait doubles after each attempt.
	firstWait = 2 * time.Second
)

// Key is an API key that does not show up when it is printed or encoded.
type Key string

// Format implements fmt.Formatter, for every verb.
func (Key) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, "[redacted]") }

// MarshalText implements encoding.TextMarshaler, which log/slog also uses.
func (Key) MarshalText() ([]byte, error) { return []byte("[redacted]"), nil }

// GeminiConfig configures NewGemini. Only Key and Budget are required.
type GeminiConfig struct {
	Key Key
	// Budget covers every call of the proposer, during its whole life.
	Budget Budget

	// Model and the prices, in dollars per million tokens, go together: another
	// model needs its own prices. Output includes thinking.
	Model       string
	InputPrice  float64
	OutputPrice float64
	// ThinkingLevel is MINIMAL, LOW, MEDIUM or HIGH, depending on the model.
	// Empty means LOW for the default model and the choice of the provider for
	// the others.
	ThinkingLevel string

	BaseURL string
	// MaxOutputTokens limits each answer, with its thinking.
	MaxOutputTokens int
	// MaxAttempts is how many times one proposal may call the provider when it
	// is unavailable. A bad answer is never asked again.
	MaxAttempts int
	// Timeout limits each attempt.
	Timeout time.Duration
	// HTTPClient is optional. Redirects are never followed, because they would
	// take the key to another host.
	HTTPClient *http.Client
}

// Gemini asks the Gemini API for a patch. It is safe for concurrent use.
//
// Contract: https://aistudio.google.com/api-reference/generate-content
type Gemini struct {
	config   GeminiConfig // without the key
	key      func() string
	endpoint string
	client   *http.Client
	ledger   *ledger
	sleep    func(context.Context, time.Duration) error
}

var _ Proposer = (*Gemini)(nil)

var (
	modelName  = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,99}$`)
	statusName = regexp.MustCompile(`^[A-Za-z_]{1,40}$`)
)

// NewGemini returns a proposer that uses the Gemini API.
func NewGemini(c GeminiConfig) (*Gemini, error) {
	if c.Model == "" {
		if c.InputPrice != 0 || c.OutputPrice != 0 {
			return nil, errors.New("gemini: prices without a model")
		}
		c.Model, c.InputPrice, c.OutputPrice = DefaultGeminiModel, DefaultGeminiInputPrice, DefaultGeminiOutputPrice
		if c.ThinkingLevel == "" {
			c.ThinkingLevel = DefaultGeminiThinkingLevel
		}
	}
	if c.BaseURL == "" {
		c.BaseURL = DefaultGeminiBaseURL
	}
	if c.MaxOutputTokens == 0 {
		c.MaxOutputTokens = DefaultGeminiMaxOutput
	}
	if c.MaxAttempts == 0 {
		c.MaxAttempts = DefaultGeminiMaxAttempts
	}
	if c.Timeout == 0 {
		c.Timeout = DefaultGeminiTimeout
	}
	price := func(p float64) bool { return p > 0 && !math.IsInf(p, 0) }
	switch {
	case c.Key == "":
		return nil, errors.New("gemini: the API key is missing")
	case strings.ContainsFunc(string(c.Key), func(r rune) bool { return r <= ' ' || r > '~' }):
		return nil, errors.New("gemini: the API key has invalid characters")
	case !modelName.MatchString(c.Model):
		return nil, errors.New("gemini: the model name is not valid")
	case !price(c.InputPrice) || !price(c.OutputPrice):
		return nil, fmt.Errorf("gemini: the prices of %s are missing", c.Model)
	case c.MaxOutputTokens < 0 || c.MaxAttempts < 0 || c.Timeout < 0:
		return nil, errors.New("gemini: a limit is negative")
	}
	base, err := url.Parse(c.BaseURL)
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("gemini: the base URL is not valid")
	}
	if base.Scheme != "https" && (base.Scheme != "http" || !loopback(base.Hostname())) {
		return nil, errors.New("gemini: the base URL must use https")
	}

	client := http.Client{}
	if c.HTTPClient != nil {
		client = *c.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// fmt prints private fields without calling their methods, so the key is
	// kept where it has nothing to print.
	key := string(c.Key)
	c.Key = ""
	return &Gemini{
		config:   c,
		key:      func() string { return key },
		endpoint: strings.TrimSuffix(base.String(), "/") + "/v1beta/models/" + c.Model + ":generateContent",
		client:   &client,
		ledger:   &ledger{limit: c.Budget},
		sleep:    sleep,
	}, nil
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type (
	part struct {
		Text    string `json:"text"`
		Thought bool   `json:"thought,omitempty"`
	}
	content struct {
		Role  string `json:"role,omitempty"`
		Parts []part `json:"parts"`
	}
	thinkingConfig struct {
		ThinkingLevel string `json:"thinkingLevel"`
	}
	generationConfig struct {
		MaxOutputTokens    int             `json:"maxOutputTokens"`
		ResponseMIMEType   string          `json:"responseMimeType"`
		ResponseJSONSchema json.RawMessage `json:"responseJsonSchema"`
		ThinkingConfig     *thinkingConfig `json:"thinkingConfig,omitempty"`
	}
	generateRequest struct {
		SystemInstruction content          `json:"systemInstruction"`
		Contents          []content        `json:"contents"`
		GenerationConfig  generationConfig `json:"generationConfig"`
		// Store is false, so that the request is not kept in the logs of the
		// project.
		Store bool `json:"store"`
	}
	usageMetadata struct {
		PromptTokenCount        int64 `json:"promptTokenCount"`
		ToolUsePromptTokenCount int64 `json:"toolUsePromptTokenCount"`
		CandidatesTokenCount    int64 `json:"candidatesTokenCount"`
		ThoughtsTokenCount      int64 `json:"thoughtsTokenCount"`
	}
	generateResponse struct {
		Candidates []struct {
			Content      content `json:"content"`
			FinishReason string  `json:"finishReason"`
		} `json:"candidates"`
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		UsageMetadata *usageMetadata `json:"usageMetadata"`
		ModelVersion  string         `json:"modelVersion"`
	}
)

// Propose implements Proposer.
func (g *Gemini) Propose(ctx context.Context, req Request) (Proposal, error) {
	t, err := locate(req)
	if err != nil {
		return Proposal{}, err
	}
	question, err := t.question(req.Finding.Rule)
	if err != nil {
		return Proposal{}, err
	}
	request := generateRequest{
		SystemInstruction: content{Parts: []part{{Text: instructions}}},
		Contents:          []content{{Role: "user", Parts: []part{{Text: question}}}},
		GenerationConfig: generationConfig{
			MaxOutputTokens:    g.config.MaxOutputTokens,
			ResponseMIMEType:   "application/json",
			ResponseJSONSchema: answerSchema,
		},
	}
	if g.config.ThinkingLevel != "" {
		request.GenerationConfig.ThinkingConfig = &thinkingConfig{g.config.ThinkingLevel}
	}
	body, err := json.Marshal(request)
	if err != nil {
		return Proposal{}, err
	}

	var p Proposal
	text, err := g.ask(ctx, body, &p.Usage)
	if err != nil {
		return p, err
	}
	text, err = t.apply(text)
	if err != nil {
		return p, err
	}
	p.Patch = verify.Patch{Diff: text, Finding: req.Finding, Author: verify.AuthorAI}
	return p, nil
}

// ask calls the provider until it answers, within the budget and the number of
// attempts.
func (g *Gemini) ask(ctx context.Context, body []byte, usage *Usage) (string, error) {
	// A token has at least one byte, so the size of the body is more than the
	// tokens of the prompt.
	worst := g.cost(int64(len(body)), int64(g.config.MaxOutputTokens))
	var last error
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", unavailable(err)
		}
		if err := g.ledger.reserve(worst); err != nil {
			if last != nil {
				return "", fmt.Errorf("%w, after: %w", err, last)
			}
			return "", err
		}
		usage.Provider = "gemini"
		if usage.Model == "" {
			usage.Model = g.config.Model
		}
		usage.Calls++

		text, retry, err := g.call(ctx, body, worst, usage)
		if err == nil || !retry.allowed || attempt >= g.config.MaxAttempts || ctx.Err() != nil {
			return text, err
		}
		last = err
		wait := retry.after
		if wait > maxWait {
			return "", fmt.Errorf("%w; it asks to wait %s", err, wait)
		}
		if wait == 0 {
			wait = min(maxWait, firstWait<<min(attempt-1, 10))
			wait += rand.N(wait / 4) //nolint:gosec // it only spreads the attempts
		}
		if err := g.sleep(ctx, wait); err != nil {
			return "", fmt.Errorf("%w, while waiting after: %w", unavailable(err), last)
		}
	}
}

// retry says whether another attempt may work, and when. Zero means that the
// provider did not say when.
type retry struct {
	allowed bool
	after   time.Duration
}

func unavailable(cause error) error { return fmt.Errorf("%w: %w", ErrUnavailable, cause) }

// call makes one attempt. The worst case is already in the ledger and stays
// there when the real cost is unknown.
func (g *Gemini) call(ctx context.Context, body []byte, worst float64, usage *Usage) (string, retry, error) {
	ctx, cancel := context.WithTimeout(ctx, g.config.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.endpoint, bytes.NewReader(body))
	if err != nil {
		return "", retry{}, g.transportError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", g.key())
	resp, err := g.client.Do(req)
	if err != nil {
		return "", retry{allowed: true}, g.transportError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))

	if resp.StatusCode != http.StatusOK {
		// A request that was not accepted costs nothing. A failure of the server
		// may have happened after the work.
		if resp.StatusCode < http.StatusInternalServerError {
			g.ledger.settle(worst, 0)
		}
		again, status := readError(resp, data)
		return "", again, fmt.Errorf("%w: HTTP %d%s", ErrUnavailable, resp.StatusCode, status)
	}
	if err != nil {
		return "", retry{allowed: true}, g.transportError(err)
	}
	if len(data) > maxResponseBytes {
		return "", retry{}, invalidAnswer("the response has more than %d bytes", maxResponseBytes)
	}
	var response generateResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return "", retry{}, invalidAnswer("the response is not the expected JSON")
	}
	g.record(response, worst, usage)
	text, err := readResponse(response)
	return text, retry{}, err
}

// transportError describes a failed request. A custom transport could put the
// headers in its error, so the text is checked for the key.
func (g *Gemini) transportError(err error) error {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	if strings.Contains(err.Error(), g.key()) {
		return unavailable(errors.New("the request failed, and the reason is hidden because it has the API key"))
	}
	return unavailable(err)
}

func (g *Gemini) cost(input, output int64) float64 {
	return (float64(input)*g.config.InputPrice + float64(output)*g.config.OutputPrice) / 1e6
}

// record adds what the provider says it used.
func (g *Gemini) record(r generateResponse, worst float64, usage *Usage) {
	if modelName.MatchString(r.ModelVersion) {
		usage.Model = r.ModelVersion
	}
	u := r.UsageMetadata
	if u == nil {
		return
	}
	// Bounded, so that a bad number cannot give budget back or overflow.
	count := func(n int64) int64 { return min(max(n, 0), 1<<40) }
	input := count(u.PromptTokenCount) + count(u.ToolUsePromptTokenCount)
	thinking := count(u.ThoughtsTokenCount)
	output := count(u.CandidatesTokenCount) + thinking
	if input == 0 {
		return // every call has a prompt, so these numbers are wrong
	}
	cost := g.cost(input, output)
	g.ledger.settle(worst, cost)
	usage.InputTokens += input
	usage.OutputTokens += output
	usage.ThinkingTokens += thinking
	usage.CostUSD += cost
}

// readResponse returns the text of a complete answer.
func readResponse(r generateResponse) (string, error) {
	if reason := r.PromptFeedback.BlockReason; reason != "" {
		return "", fmt.Errorf("%w: the prompt was blocked%s", ErrRefused, label(reason))
	}
	if len(r.Candidates) == 0 {
		return "", invalidAnswer("there is no candidate")
	}
	c := r.Candidates[0]
	switch c.FinishReason {
	case "STOP":
	case "SAFETY", "RECITATION", "LANGUAGE", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII":
		return "", fmt.Errorf("%w%s", ErrRefused, label(c.FinishReason))
	case "MAX_TOKENS":
		return "", invalidAnswer("it was cut at the limit of tokens")
	default:
		return "", invalidAnswer("it did not finish%s", label(c.FinishReason))
	}
	var text strings.Builder
	for _, p := range c.Content.Parts {
		if !p.Thought {
			text.WriteString(p.Text)
		}
	}
	return text.String(), nil
}

// label shows a code of the provider, and nothing else that it may have sent.
func label(code string) string {
	if !statusName.MatchString(code) {
		return ""
	}
	return " (" + code + ")"
}

// readError decides whether to try again after an HTTP error. The message of the
// provider is not repeated, because it may quote the request.
//
// The documentation of generateContent does not describe the wait of a 429. The
// Retry-After header and google.rpc.RetryInfo are used when they are there.
func readError(resp *http.Response, data []byte) (retry, string) {
	var body struct {
		Error struct {
			Status  string          `json:"status"`
			Code    json.RawMessage `json:"code"`
			Details []struct {
				RetryDelay string `json:"retryDelay"`
				Violations []struct {
					QuotaID string `json:"quotaId"`
				} `json:"violations"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(data, &body) // without it, the HTTP status is enough

	again := retry{after: retryAfter(resp.Header.Get("Retry-After"))}
	switch resp.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		again.allowed = true
	}
	// Waiting a few seconds does not bring back the quota of a day.
	if string(body.Error.Code) == `"quota_exceeded"` {
		again.allowed = false
	}
	for _, d := range body.Error.Details {
		if delay, err := time.ParseDuration(d.RetryDelay); err == nil {
			again.after = max(again.after, delay)
		}
		for _, v := range d.Violations {
			if strings.Contains(v.QuotaID, "PerDay") {
				again.allowed = false
			}
		}
	}
	return again, label(body.Error.Status)
}

// retryAfter reads seconds or a date.
func retryAfter(value string) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 31); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(at))
	}
	return 0
}
