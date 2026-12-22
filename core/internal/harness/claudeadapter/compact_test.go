package claudeadapter

import (
	"strings"
	"testing"
)

const sampleSummary = `This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.

<system-reminder>
<tools-used-before-summary>AskUserQuestion, Bash, Edit</tools-used-before-summary>
</system-reminder>
Summary:
1. Primary Request and Intent:
   - Update the docs.
2. Key Technical Concepts:
   - Go sidecar.

If you need specific details from before compaction (like exact code snippets, error messages, or content you generated), read the full transcript at: /tmp/x.jsonl
Continue the conversation from where it left off without asking the user any further questions.`

func TestCompactSummaryKeepsOnlyWhatIsWorthReading(t *testing.T) {
	got := CompactSummary(sampleSummary)
	for _, gone := range []string{"This session is being continued", "<system-reminder>", "tools-used-before-summary", "If you need specific details", "Continue the conversation", "/tmp/x.jsonl"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q left in:\n%s", gone, got)
		}
	}
	for _, kept := range []string{"**Tools used before this summary:** `AskUserQuestion`, `Bash`, `Edit`", "**Summary**\n\n1. Primary Request and Intent:", "   - Update the docs.", "2. Key Technical Concepts:"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q missing from:\n%s", kept, got)
		}
	}
}

func TestCompactSummaryOfPlainTextIsUntouched(t *testing.T) {
	if got := CompactSummary("  Just a summary.  "); got != "Just a summary." {
		t.Fatalf("%q", got)
	}
}

// Live: the boundary draws the divider, and the summary entry that follows fills
// it in; it is never a message of its own.
func TestLiveCompactionDrawsOneDividerWithItsSummary(t *testing.T) {
	p := NewProjection()
	boundary := p.Apply(frame(`{"type":"system","subtype":"compact_boundary","compactMetadata":{"trigger":"auto","preTokens":900000,"postTokens":9000}}`))
	if len(boundary) != 1 || boundary[0].Compaction == nil || boundary[0].Compaction.Phase != "done" || boundary[0].Compaction.TokensBefore != 900000 {
		t.Fatalf("boundary chunks %+v", boundary)
	}
	summary := p.Apply(frame(`{"type":"user","isCompactSummary":true,"message":{"content":"This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Goal"}}`))
	if len(summary) != 1 || summary[0].Compaction == nil || summary[0].Compaction.Phase != "summary" || !strings.Contains(summary[0].Compaction.Summary, "1. Goal") {
		t.Fatalf("summary chunks %+v", summary)
	}
	p.Flush(nil)
	if len(p.Records) != 1 || !p.Records[0].IsCompaction() || !strings.Contains(p.Records[0].Content, "1. Goal") || p.Records[0].Compaction.Reason != "auto" {
		t.Fatalf("records %+v", p.Records)
	}
}
