package runtime

import (
	"sort"
	"time"

	"github.com/Ady-JK/paladin/core/internal/session"
	"github.com/Ady-JK/paladin/core/internal/transcript"
)

// A snapshot is taken just before its prompt is sent, so the prompt's own time
// follows it by moments. remapBefore and remapAfter bound how far from the
// snapshot a user message may be and still be the turn it belongs to.
const (
	remapBefore = 5 * time.Second
	remapAfter  = 2 * time.Minute
)

type userRow struct {
	index   int
	id      string // the harness's id for the turn; empty when it has none
	created time.Time
}

// historyUserRows lists the history's user rows in order. A row is a user row by
// the same rule readUndoHistory uses to number turns.
func historyUserRows(turns []transcript.Turn) []userRow {
	var rows []userRow
	at := 0
	for _, turn := range turns {
		for i, msg := range turn.Messages {
			if i == 0 && msg.Role == transcript.RoleUser && !msg.Replay && !session.IsNotifyMessage(msg) {
				rows = append(rows, userRow{index: at, id: msg.HarnessTurn, created: msg.CreatedAt})
			}
			at++
		}
	}
	return rows
}

// remapTurnSnapshots moves a session's turn snapshots to the numbers their turns
// have after the history was replaced. A snapshot is keyed by the index of its
// user row, and a harness re-import changes every index, so without this a
// turn's snapshot ends up on another row or on none, and its changes card is
// missing.
//
// A snapshot that sits on a user row follows the harness's id for that turn; a
// turn with no id stays where it is, and one gone from the new history is
// dropped. A snapshot that sits on no user row (an earlier re-import already
// moved it) is matched to the user message sent just after it was taken.
func remapTurnSnapshots(dir string, before, after []transcript.Turn) error {
	list, err := readRawTurnSnapshots(dir)
	if err != nil || len(list) == 0 {
		return err
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
	oldRows := map[int]userRow{}
	for _, row := range historyUserRows(before) {
		oldRows[row.index] = row
	}
	newRows := historyUserRows(after)
	newByID := map[string]int{}
	for _, row := range newRows {
		if row.id != "" {
			newByID[row.id] = row.index
		}
	}
	rowAt := map[int]userRow{}
	for _, row := range newRows {
		rowAt[row.index] = row
	}
	claimed := map[int]bool{}
	out := make([]TurnSnapshot, 0, len(list))
	for _, snap := range list {
		moved := -1
		if row, ok := oldRows[snap.Turn]; ok {
			if row.id == "" {
				moved = snap.Turn
			} else if at, found := newByID[row.id]; found {
				moved = at
			}
			// A number that lands on a user row by chance (it dates from an earlier
			// history) names the wrong turn: the prompt must follow the snapshot.
			if moved >= 0 && row.id != "" && !sentWithin(rowAt[moved], snap.At) {
				moved = -1
			}
		}
		if moved < 0 {
			moved = userRowSentAfter(newRows, snap.At, claimed)
		}
		if moved < 0 || claimed[moved] {
			continue
		}
		claimed[moved] = true
		snap.Turn = moved
		out = append(out, snap)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Turn < out[j].Turn })
	return writeTurnSnapshots(dir, out)
}

// sentWithin reports whether a row's prompt was written when a snapshot says its
// turn began. A row with no time cannot disagree.
func sentWithin(row userRow, at time.Time) bool {
	if row.created.IsZero() || at.IsZero() {
		return true
	}
	d := row.created.Sub(at)
	return d >= -remapBefore && d <= remapAfter
}

// userRowSentAfter is the index of the unclaimed user row written closest after
// at, or -1.
func userRowSentAfter(rows []userRow, at time.Time, claimed map[int]bool) int {
	best, found := time.Duration(1<<62), -1
	for _, row := range rows {
		if claimed[row.index] || row.created.IsZero() {
			continue
		}
		d := row.created.Sub(at)
		if d < -remapBefore || d > remapAfter {
			continue
		}
		if d < 0 {
			d = -d
		}
		if d < best {
			best, found = d, row.index
		}
	}
	return found
}
