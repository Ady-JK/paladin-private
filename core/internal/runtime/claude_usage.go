package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/Ady-JK/paladin/core/internal/agent"
	"github.com/Ady-JK/paladin/core/internal/atomicfile"
	"github.com/Ady-JK/paladin/core/internal/claude"
	"github.com/Ady-JK/paladin/core/internal/session"
)

type claudeCallUsage struct {
	Model string
	Usage claude.Raw
}

// claudeCostCheckpoint is the CLI's running cost for one conversation, kept so
// a restart can tell how much of its next total is new. The CLI restores a
// resumed conversation's cost, so each total covers its whole history.
type claudeCostCheckpoint struct {
	// ThreadID is the CLI conversation the figures belong to. Checkpoints
	// written before it was recorded have none.
	ThreadID string             `json:"threadId,omitempty"`
	Cost     float64            `json:"cost"`
	Models   map[string]float64 `json:"models"`
}

const claudeCostFile = "claude-cost.json"

// readClaudeCost returns the saved running cost when it belongs to threadID. A
// checkpoint from before thread ids were kept is taken for the current thread:
// a different conversation resets the id first (see claudeThreadFor).
func readClaudeCost(dir, threadID string) (claudeCostCheckpoint, bool) {
	var cp claudeCostCheckpoint
	b, err := os.ReadFile(filepath.Join(dir, claudeCostFile))
	if err != nil || json.Unmarshal(b, &cp) != nil || cp.Cost <= 0 {
		return claudeCostCheckpoint{}, false
	}
	if cp.ThreadID != "" && cp.ThreadID != threadID {
		return claudeCostCheckpoint{}, false
	}
	return cp, true
}

func (c *claudeRun) noteUsage(raw claude.Raw) {
	if raw.Str("type") == "stream_event" {
		c.noteStreamUsage(raw)
		return
	}
	if raw.Str("type") != "assistant" {
		return
	}
	m := raw.Obj("message")
	usage := m.Obj("usage")
	if len(usage) == 0 {
		return
	}
	if c.usageCalls == nil {
		c.usageCalls = map[string]claudeCallUsage{}
	}
	id := m.Str("id")
	if id == "" {
		id = raw.Str("uuid")
	}
	old := c.usageCalls[id]
	// Complete thinking/text blocks can share an API message id. Keep one
	// final token report, not one bill for each block.
	if old.Usage.Int("output_tokens") > usage.Int("output_tokens") {
		return
	}
	c.usageCalls[id] = claudeCallUsage{Model: m.Str("model"), Usage: usage}
}

// noteStreamUsage reads the output a message really produced. The CLI's
// complete assistant events carry the count from when each block was cut, a few
// tokens, and only the stream's closing message_delta has the final figure.
// Each stream is tracked on its own: a subagent's messages interleave with the
// main one's.
func (c *claudeRun) noteStreamUsage(raw claude.Raw) {
	e := raw.Obj("event")
	key := raw.Str("parent_tool_use_id")
	switch e.Str("type") {
	case "message_start":
		m := e.Obj("message")
		if c.streamMsgs == nil {
			c.streamMsgs = map[string]string{}
		}
		c.streamMsgs[key] = m.Str("id")
		if usage := m.Obj("usage"); len(usage) > 0 && m.Str("id") != "" {
			if c.usageCalls == nil {
				c.usageCalls = map[string]claudeCallUsage{}
			}
			if _, seen := c.usageCalls[m.Str("id")]; !seen {
				c.usageCalls[m.Str("id")] = claudeCallUsage{Model: m.Str("model"), Usage: usage}
			}
		}
	case "message_delta":
		id := c.streamMsgs[key]
		output := e.Obj("usage").Int("output_tokens")
		call, ok := c.usageCalls[id]
		if id == "" || !ok || output <= call.Usage.Int("output_tokens") {
			return
		}
		usage := make(claude.Raw, len(call.Usage)+1)
		for k, v := range call.Usage {
			usage[k] = v
		}
		usage["output_tokens"], _ = json.Marshal(output)
		c.usageCalls[id] = claudeCallUsage{Model: call.Model, Usage: usage}
	}
}

func (c *claudeRun) persistClaudeUsage(result claude.Raw) error {
	total := result.Float("total_cost_usd")
	c.th.mu.Lock()
	delta := total - c.th.cost
	if delta < 0 {
		delta = total
	}
	previous := c.th.costModels
	c.th.cost = total
	current := map[string]float64{}
	for name, model := range result.Obj("modelUsage") {
		current[name] = claude.Decode(model).Float("costUSD")
	}
	c.th.costModels = current
	c.th.mu.Unlock()
	calls := c.usageCalls
	if len(calls) == 0 {
		calls = map[string]claudeCallUsage{"result": {Model: c.model, Usage: result.Obj("usage")}}
	}
	count := map[string]int{}
	for _, call := range calls {
		count[call.Model]++
	}
	prices := map[string]float64{}
	used := 0.0
	for model := range count {
		if before, ok := previous[model]; ok {
			price := current[model] - before
			if price < 0 {
				price = current[model]
			}
			prices[model] = price
			used += price
		}
	}
	if used == 0 {
		weight := 0.0
		for model := range count {
			weight += current[model]
		}
		if weight > 0 {
			for model := range count {
				prices[model] = delta * current[model] / weight
			}
		} else {
			prices[c.model] = delta
		}
	} else if used != delta {
		for model, price := range prices {
			prices[model] = price * delta / used
		}
	}
	for _, call := range calls {
		u := call.Usage
		model := call.Model
		if model == "" {
			model = c.model
		}
		input := u.Int("input_tokens") + u.Int("cache_read_input_tokens") + u.Int("cache_creation_input_tokens")
		output := u.Int("output_tokens")
		if input == 0 && output == 0 {
			continue
		}
		price := prices[model] / float64(max(1, count[model]))
		counters := session.Counters{PromptTokens: input, CompletionTokens: output, ReasoningTokens: u.Obj("output_tokens_details").Int("thinking_tokens"), CacheReadTokens: u.Int("cache_read_input_tokens"), CacheWriteTokens: u.Int("cache_creation_input_tokens"), TotalTokens: input + output, ListCost: price, HasCost: true, CostEstimated: true}
		session.RecordCall(c.sess.UsagePath(), c.req.SessionID, model, counters)
		c.outTokens += output
	}
	window := result.Obj("modelUsage").Obj(c.model).Int("contextWindow")
	reading := c.contextTokens
	if reading == 0 {
		u := result.Obj("usage")
		reading = u.Int("input_tokens") + u.Int("cache_read_input_tokens") + u.Int("cache_creation_input_tokens")
	}
	session.RecordContext(c.sess.UsagePath(), c.req.SessionID, c.model, session.ContextReading{Tokens: reading, Window: window})
	c.r.rememberContextWindow(HarnessClaude, c.model, window)
	c.send(agent.ChatChunk{UsageChanged: true})
	c.usageCalls = nil
	b, err := json.Marshal(claudeCostCheckpoint{ThreadID: c.th.threadID, Cost: total, Models: current})
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(c.sess.Dir, claudeCostFile), b)
}
