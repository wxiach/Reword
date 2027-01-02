//go:build windows

package audio

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsSystemOutputVolume(t *testing.T) {
	level, muted, ok := systemOutputVolume()
	if !ok {
		t.Skip("no default audio render endpoint available in this environment")
	}
	if level < 0 || level > 1.01 {
		t.Fatalf("unexpected system volume scalar: %v (muted=%v)", level, muted)
	}
	t.Logf("Windows default output volume=%.2f muted=%v", level, muted)
}

func TestWindowsDuckAndUnduckIdempotent(t *testing.T) {
	dir := t.TempDir()
	SetDuckStateDir(dir)
	defer SetDuckStateDir("")

	DuckOtherApps()
	DuckOtherApps()
	UnduckOtherApps()
	UnduckOtherApps()

	// Normal Unduck must clean up crash-recovery file.
	if _, err := os.Stat(filepath.Join(dir, duckStateFilename)); !os.IsNotExist(err) {
		t.Fatalf("expected duck state file removed after Unduck, err=%v", err)
	}

	// Simulate leftover crash state file -> RecoverDuckedApps cleans it up cleanly.
	saveDuckState([]duckedSessionRecord{{InstanceID: "non-existent-session", PID: 999999}})
	if _, err := os.Stat(filepath.Join(dir, duckStateFilename)); err != nil {
		t.Fatalf("expected duck state file written: %v", err)
	}
	RecoverDuckedApps()
	if _, err := os.Stat(filepath.Join(dir, duckStateFilename)); !os.IsNotExist(err) {
		t.Fatalf("expected duck state file cleared after RecoverDuckedApps, err=%v", err)
	}

	// Corrupt JSON state file must not panic and must be cleaned up automatically.
	corruptPath := filepath.Join(dir, duckStateFilename)
	if err := os.WriteFile(corruptPath, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	RecoverDuckedApps()
	if _, err := os.Stat(corruptPath); !os.IsNotExist(err) {
		t.Fatalf("expected corrupt duck state file removed after RecoverDuckedApps, err=%v", err)
	}
}
