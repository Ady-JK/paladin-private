package claude

import "testing"

func TestConversationCrossesACompactionBoundary(t *testing.T) {
	entries := []Raw{
		Decode([]byte(`{"type":"user","uuid":"u1","parentUuid":null,"message":{"content":"first"}}`)),
		Decode([]byte(`{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"id":"m1","content":[{"type":"text","text":"one"}]}}`)),
		// The boundary has no parent; the entry before it is its logical parent.
		Decode([]byte(`{"type":"system","subtype":"compact_boundary","uuid":"b1","parentUuid":null,"logicalParentUuid":"a1"}`)),
		Decode([]byte(`{"type":"user","uuid":"s1","parentUuid":"b1","isCompactSummary":true,"message":{"content":"summary"}}`)),
		Decode([]byte(`{"type":"assistant","uuid":"a2","parentUuid":"s1","message":{"id":"m2","content":[{"type":"text","text":"two"}]}}`)),
	}
	var got []string
	for _, r := range Conversation(entries) {
		got = append(got, r.Str("uuid"))
	}
	if want := "u1 a1 b1 s1 a2"; join(got) != want {
		t.Fatalf("chain %q, want %q", join(got), want)
	}
}

func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += " "
		}
		out += v
	}
	return out
}

func TestLocalCommandEntries(t *testing.T) {
	cmd := Decode([]byte(`{"type":"user","message":{"content":"<command-name>/model</command-name>\n            <command-message>model</command-message>\n            <command-args>claude-sonnet-5-5</command-args>"}}`))
	if name, args, ok := LocalCommand(cmd); !ok || name != "/model" || args != "claude-sonnet-5-5" {
		t.Fatalf("command %q %q %v", name, args, ok)
	}
	if _, _, ok := LocalCommand(Decode([]byte(`{"type":"user","message":{"content":"please run /model"}}`))); ok {
		t.Fatal("an ordinary message was read as a command")
	}
	for _, raw := range []string{
		`{"type":"user","message":{"content":"<local-command-stdout>Compacted </local-command-stdout>"}}`,
		`{"type":"user","message":{"content":"<local-command-caveat>The command below was run directly</local-command-caveat>"}}`,
		`{"type":"system","subtype":"local_command","content":"<local-command-stdout>Goal set</local-command-stdout>"}`,
	} {
		if !IsLocalOutput(Decode([]byte(raw))) {
			t.Fatalf("not recognised as local output: %s", raw)
		}
	}
	if IsLocalOutput(Decode([]byte(`{"type":"user","message":{"content":"hello"}}`))) {
		t.Fatal("a message was read as command output")
	}
}

func TestInjectedPromptsAreNotTyped(t *testing.T) {
	for _, raw := range []string{
		`{"type":"user","origin":{"kind":"task-notification"},"promptSource":"system","message":{"content":"<task-notification>done</task-notification>"}}`,
		`{"type":"user","message":{"content":"[Request interrupted by user]"}}`,
		`{"type":"user","message":{"content":"[Request interrupted by user for tool use]"}}`,
	} {
		if !IsInjectedPrompt(Decode([]byte(raw))) {
			t.Fatalf("not recognised as injected: %s", raw)
		}
	}
	if IsInjectedPrompt(Decode([]byte(`{"type":"user","promptSource":"sdk","message":{"content":"fix the bug"}}`))) {
		t.Fatal("a typed prompt was treated as injected")
	}
}
