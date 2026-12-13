package eval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/wloophq/wloop/plugins/slack/host"
)

// Per-call caps: every call carries one, and the run's budget reserves it
// before the call starts.
const (
	ExtractorCallUSD = 0.5
	JudgeCallUSD     = 1.0
)

// Key says what produced a stage file; a cached file is reused only under
// the same key.
type Key struct {
	Tier      string `json:"tier"`
	Language  string `json:"language"`
	Now       string `json:"now"`
	PromptSHA string `json:"prompt_sha"`
}

type sidecar struct {
	Key
	Call
}

// Call is what the call behind a stage file cost. Tokens are what it read
// and wrote apart from the prompt cache; each count is 0 when the agent did
// not report it.
type Call struct {
	CostUSD          float64 `json:"cost_usd"`
	Model            string  `json:"model,omitempty"`
	Tokens           int64   `json:"tokens,omitempty"`
	CacheReadTokens  int64   `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64   `json:"cache_write_tokens,omitempty"`
}

func keyPath(path string) string { return strings.TrimSuffix(path, ".json") + ".key.json" }

// promptSHA hashes a call's system part, length-prefixed, only when it has
// one, so a call without one keeps the key it had before system parts.
func promptSHA(system, prompt, schema string) string {
	in := prompt + "\x00" + schema
	if system != "" {
		in = strconv.Itoa(len(system)) + ":" + system + in
	}
	h := sha256.Sum256([]byte(in))
	return hex.EncodeToString(h[:])
}

// StaleError is a stage file whose key differs from the call's.
type StaleError struct{ Path string }

func (e *StaleError) Error() string {
	return fmt.Sprintf("%s was produced under another key (tier, language, now or prompt); move it away or use another --out or --label", e.Path)
}

var ErrBudget = errors.New("the run stopped before passing --max-usd")

// budget reserves each call's cap before it starts, so the calls in flight
// can never take the run past max. A call that fits only once others settle
// waits for them; one that cannot fit stops the run.
type budget struct {
	mu                   sync.Mutex
	settled              *sync.Cond
	max, spent, reserved float64
	stopped              bool
}

func newBudget(max float64) *budget {
	b := &budget{max: max}
	b.settled = sync.NewCond(&b.mu)
	return b
}

func (b *budget) reserve(c float64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for {
		if b.stopped || b.spent+c > b.max+1e-9 {
			b.stopped = true
			return false
		}
		if b.spent+b.reserved+c <= b.max+1e-9 {
			b.reserved += c
			return true
		}
		b.settled.Wait()
	}
}

func (b *budget) settle(reserved, cost float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reserved -= reserved
	b.spent += cost
	b.settled.Broadcast()
}

func (b *budget) state() (spent float64, stopped bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.spent, b.stopped
}

// stage is one cached call: its file, its key and what it may spend.
type stage struct {
	inner    host.Asker
	budget   *budget
	path     string
	language string
	now      string
	// override, when set, gives the call's system part and prompt in place of the asked ones.
	override func() (system, prompt string)
}

func (s stage) key(q host.Ask) Key {
	return Key{Tier: string(q.Tier), Language: s.language, Now: s.now, PromptSHA: promptSHA(q.System, q.Prompt, q.Schema)}
}

// cached is the stage file when its key matches k, nil when there is none.
func (s stage) cached(k Key) ([]byte, error) {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var sc sidecar
	if err := readJSON(keyPath(s.path), &sc); err != nil || sc.Key != k {
		return nil, &StaleError{Path: s.path}
	}
	return raw, nil
}

// Ask answers from the stage file, or makes the call within the budget and
// writes the file with its key.
func (s stage) Ask(ctx context.Context, q host.Ask) (host.Answer, error) {
	if s.override != nil {
		q.System, q.Prompt = s.override()
	}
	k := s.key(q)
	raw, err := s.cached(k)
	if err != nil {
		return host.Answer{}, err
	}
	if raw != nil {
		return host.Answer{JSON: raw}, nil
	}
	if !s.budget.reserve(q.MaxCostUSD) {
		return host.Answer{}, ErrBudget
	}
	ans, err := s.inner.Ask(ctx, q)
	cost := q.MaxCostUSD
	if ans.CostUSD != nil {
		cost = *ans.CostUSD
	}
	s.budget.settle(q.MaxCostUSD, cost)
	if err != nil {
		return ans, err
	}
	var doc any
	if json.Unmarshal(ans.JSON, &doc) != nil {
		return ans, fmt.Errorf("%w: the answer is not JSON", host.ErrUnfit)
	}
	if err := writeJSON(s.path, doc); err != nil {
		return ans, err
	}
	return ans, writeJSON(keyPath(s.path), sidecar{Key: k, Call: Call{CostUSD: cost, Model: ans.Model, Tokens: ans.Tokens,
		CacheReadTokens: ans.CacheReadTokens, CacheWriteTokens: ans.CacheWriteTokens}})
}

// forget removes a stage file whose answer turned out unfit, so the next
// run asks again.
func (s stage) forget() {
	os.Remove(s.path)
	os.Remove(keyPath(s.path))
}

// stageSidecar is what the call behind a stage file spent; false when
// there is no such call.
func stageSidecar(path string) (sidecar, bool) {
	var sc sidecar
	if readJSON(keyPath(path), &sc) != nil {
		return sidecar{}, false
	}
	return sc, true
}

// fill replaces each placeholder of tmpl once, in one pass, so a value that
// holds a placeholder stays as written.
func fill(tmpl string, values map[string]string) string {
	var pairs []string
	for k, v := range values {
		pairs = append(pairs, "{{"+k+"}}", v)
	}
	return strings.NewReplacer(pairs...).Replace(tmpl)
}
