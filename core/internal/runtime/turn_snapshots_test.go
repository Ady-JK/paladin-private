package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// After a compaction history is shorter, so the next turn is numbered below
// snapshots recorded before it. Those must not outrank it: the newest turn is
// the one recorded last, whatever its number.
func TestShortenedHistoryDropsSnapshotsPastItsEnd(t *testing.T) {
	dir := t.TempDir()
	at := func(minute int) time.Time { return time.Date(2026, 11, 30, 10, minute, 0, 0, time.UTC) }
	lines := ""
	for _, s := range []TurnSnapshot{
		{Turn: 40, Tree: "t40", After: "a40", At: at(1)},
		{Turn: 1115, Tree: "t1115", After: "a1115", At: at(31)},
		{Turn: 1211, Tree: "t1211", After: "a1211", At: at(42)},
		{Turn: 308, Tree: "t308", At: at(55)}, // history was rebuilt shorter; this turn is running
	} {
		line, err := jsonLine(s)
		if err != nil {
			t.Fatal(err)
		}
		lines += line
	}
	if err := os.WriteFile(filepath.Join(dir, turnsFile), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readTurnSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Turn != 40 || got[1].Turn != 308 {
		t.Fatalf("snapshots %+v, want turns 40 and 308 with the running one last", got)
	}
}

func TestGrowingHistoryKeepsEverySnapshotInOrder(t *testing.T) {
	list := []TurnSnapshot{
		{Turn: 30, At: time.Unix(30, 0)}, {Turn: 10, At: time.Unix(10, 0)}, {Turn: 20, At: time.Unix(20, 0)},
	}
	got := liveTurnSnapshots(list)
	if len(got) != 3 || got[0].Turn != 10 || got[1].Turn != 20 || got[2].Turn != 30 {
		t.Fatalf("%+v", got)
	}
}

func jsonLine(s TurnSnapshot) (string, error) {
	b, err := json.Marshal(s)
	return string(b) + "\n", err
}
