package claudeadapter

import (
	"regexp"
	"strings"
	"time"

	"github.com/Ady-JK/paladin/core/internal/claude"
	"github.com/Ady-JK/paladin/core/internal/transcript"
)

var (
	systemReminder = regexp.MustCompile(`(?s)<system-reminder>\s*(.*?)\s*</system-reminder>`)
	toolsUsed      = regexp.MustCompile(`(?s)<tools-used-before-summary>\s*(.*?)\s*</tools-used-before-summary>`)
	// The closing instructions Claude Code appends are written to the model, not the reader.
	summaryTail = []string{"If you need specific details from before compaction", "Continue the conversation from where it left off", "Please continue the conversation from where we left off"}
)

// CompactSummary turns the entry Claude Code writes after a compaction into text
// worth reading: the summary itself, without the sentence that introduces it to
// the model, the tag wrappers, or the closing instructions to it. What is left is
// Markdown, shown the way Paladin shows its own compaction summaries.
func CompactSummary(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "This session is being continued from a previous conversation") {
		if _, rest, found := strings.Cut(text, "\n\n"); found {
			text = rest
		} else {
			text = ""
		}
	}
	for _, marker := range summaryTail {
		if i := strings.Index(text, marker); i >= 0 {
			text = text[:i]
		}
	}
	text = systemReminder.ReplaceAllStringFunc(text, func(block string) string {
		inner := systemReminder.FindStringSubmatch(block)[1]
		if m := toolsUsed.FindStringSubmatch(inner); m != nil {
			names := []string{}
			for _, name := range strings.Split(m[1], ",") {
				if name = strings.TrimSpace(name); name != "" {
					names = append(names, "`"+name+"`")
				}
			}
			if len(names) > 0 {
				return "**Tools used before this summary:** " + strings.Join(names, ", ")
			}
			return ""
		}
		return inner
	})
	text = strings.Replace(text, "Summary:\n", "**Summary**\n\n", 1)
	return strings.TrimSpace(text)
}

// Compaction builds the transcript row for a compact_boundary entry. The summary
// arrives in the next entry; SetSummary adds it.
func Compaction(boundary claude.Raw) transcript.Message {
	meta := boundary.Obj("compactMetadata")
	reason := meta.Str("trigger")
	if reason == "" {
		reason = "auto"
	}
	at := time.Now().UTC()
	if t, err := time.Parse(time.RFC3339Nano, boundary.Str("timestamp")); err == nil {
		at = t
	}
	return transcript.Message{
		Role: transcript.RoleSystem, Content: "Context compacted", CreatedAt: at,
		Compaction: &transcript.Compaction{Reason: reason, TokensBefore: meta.Int("preTokens"), TokensAfter: meta.Int("postTokens")},
	}
}

// IsCompactSummary reports whether raw is the entry holding a compaction's summary.
func IsCompactSummary(raw claude.Raw) bool {
	return raw.Str("type") == "user" && raw.Bool("isCompactSummary")
}
