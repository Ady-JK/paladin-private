package runtime

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// While a Codex turn is still running, the change list must already name the
// file it just edited: that list feeds the floating "files changed" marker.
func TestCodexRunningTurnListsItsEditedFiles(t *testing.T) {
	rt, log, _ := codexRuntime(t, "patch-hold")
	if rt.snaps == nil {
		t.Skip("snapshots are unavailable without git")
	}
	id, cwd := openCodex(t, rt)
	done := submitCodex(t, rt, id, cwd, "patch")
	log.waitFor(t, "the file change to settle", func(evs []TurnEvent) bool {
		for _, e := range evs {
			if e.Tool != nil && e.Tool.Status == "ok" {
				return true
			}
		}
		return false
	})
	// The fake only reports the edit; make it real in the folder.
	if err := os.WriteFile(filepath.Join(cwd, "new.txt"), []byte("hello\nworld\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var view SessionChangesView
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		if view, err = rt.SessionChanges(id, cwd); err != nil {
			t.Fatal(err)
		}
		if len(view.Turns) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(view.Turns) != 1 || len(view.Turns[0].Files) != 1 || view.Turns[0].Files[0].Path != "new.txt" {
		t.Fatalf("running Codex turn lists %+v", view)
	}
	rt.CancelTurn(rt.hub.RunningTurnID(id))
	awaitTurn(t, done)
}

// Codex works on a goal by itself, in turns nobody typed. They get no snapshot
// of their own, so their edits belong to the turn that set the goal: shown
// while they run, and kept once they end.
func TestCodexGoalTurnEditsJoinTheTurnThatSetTheGoal(t *testing.T) {
	rt, log, _ := codexRuntime(t, "goal-patch-hold")
	if rt.snaps == nil {
		t.Skip("snapshots are unavailable without git")
	}
	id, cwd := openCodex(t, rt)
	codexReply(t, rt, id, cwd, "/goal ship it")
	log.waitFor(t, "the goal turn's edit to settle", func(evs []TurnEvent) bool {
		for _, e := range evs {
			if e.Tool != nil && e.Tool.Name == "write" && e.Tool.Status == "ok" {
				return true
			}
		}
		return false
	})
	if err := os.WriteFile(filepath.Join(cwd, "goal.txt"), []byte("goal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	listed := func() bool {
		view, err := rt.SessionChanges(id, cwd)
		if err != nil {
			t.Fatal(err)
		}
		return len(view.Turns) == 1 && len(view.Turns[0].Files) == 1 && view.Turns[0].Files[0].Path == "goal.txt"
	}
	deadline := time.Now().Add(10 * time.Second)
	for !listed() {
		if time.Now().After(deadline) {
			t.Fatal("the running goal turn's edit is not listed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	running := rt.hub.RunningTurnID(id)
	if running == "" {
		t.Fatal("the goal turn is no longer running")
	}
	rt.CancelTurn(running)
	deadline = time.Now().Add(10 * time.Second)
	for rt.hub.Running(id) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !listed() {
		t.Fatal("the goal turn's edit was dropped when it ended")
	}
}
