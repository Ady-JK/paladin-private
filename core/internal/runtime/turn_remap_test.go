package runtime

import (
	"testing"
	"time"

	"github.com/Ady-JK/paladin/core/internal/transcript"
)

func turnOf(id string, extra int) transcript.Turn {
	msgs := []transcript.Message{{Role: transcript.RoleUser, Content: id, HarnessTurn: id, CreatedAt: sentAt[id]}}
	for range extra {
		msgs = append(msgs, transcript.Message{Role: transcript.RoleAssistant, Content: "x"})
	}
	return transcript.Turn{Messages: msgs}
}

// When each prompt was sent; a snapshot is taken moments before.
var sentAt = map[string]time.Time{
	"a": time.Date(2026, 11, 30, 9, 0, 3, 0, time.UTC), "b": time.Date(2026, 11, 30, 9, 10, 2, 0, time.UTC),
	"c": time.Date(2026, 11, 30, 9, 20, 1, 0, time.UTC), "d": time.Date(2026, 11, 30, 9, 30, 1, 0, time.UTC),
	"e": time.Date(2026, 11, 30, 9, 40, 1, 0, time.UTC),
}

// A re-import renumbers every row; each turn's snapshot must follow its turn.
func TestRemapTurnSnapshotsFollowsTheirTurns(t *testing.T) {
	dir := t.TempDir()
	before := []transcript.Turn{turnOf("a", 2), turnOf("b", 3), turnOf("c", 1), turnOf("d", 1)} // user rows at 0, 3, 7, 9
	after := []transcript.Turn{turnOf("pre1", 4), turnOf("pre2", 4), turnOf("a", 5), turnOf("b", 1), turnOf("c", 2), turnOf("e", 1)}
	// a: 10, b: 16, c: 18
	at := func(h, m int) time.Time { return time.Date(2026, 11, 30, h, m, 0, 0, time.UTC) }
	if err := writeTurnSnapshots(dir, []TurnSnapshot{
		{Turn: 0, Tree: "ta", After: "ta2", At: at(9, 0)},
		{Turn: 3, Tree: "tb", At: at(9, 10)},
		{Turn: 8, Tree: "tc", At: at(9, 20)}, // an earlier re-import left it on no user row: found by when it was taken
		{Turn: 9, Tree: "td", At: at(9, 30)}, // d is gone from the new history
		{Turn: 99, Tree: "tx", At: at(8, 0)}, // sent long before any prompt: no turn to give it to
	}); err != nil {
		t.Fatal(err)
	}
	if err := remapTurnSnapshots(dir, before, after); err != nil {
		t.Fatal(err)
	}
	got, err := readTurnSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Tree != "ta" || got[0].Turn != 10 || got[1].Tree != "tb" || got[1].Turn != 16 || got[2].Tree != "tc" || got[2].Turn != 18 {
		t.Fatalf("snapshots %+v", got)
	}
}

func TestRemapKeepsSnapshotsOfRowsWithoutAnId(t *testing.T) {
	dir := t.TempDir()
	plain := []transcript.Turn{{Messages: []transcript.Message{{Role: transcript.RoleUser, Content: "q"}, {Role: transcript.RoleAssistant, Content: "a"}}}}
	if err := writeTurnSnapshots(dir, []TurnSnapshot{{Turn: 0, Tree: "t", At: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if err := remapTurnSnapshots(dir, plain, plain); err != nil {
		t.Fatal(err)
	}
	if got, _ := readTurnSnapshots(dir); len(got) != 1 || got[0].Turn != 0 {
		t.Fatalf("snapshots %+v", got)
	}
}
