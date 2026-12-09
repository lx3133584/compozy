//go:build windows

package subprocess

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestWindowsProbeCmdBatchArgBoundary is the root-cause probe for
// compozy/compozy#2176. It reproduces the production launch boundary for the
// resolved npx.CMD warm-up command: start an uppercase-extension .CMD fixture
// through Launch with the same argument shape as npxPrepareArgs, including the
// single "exit 0" argument that contains a space, and record how cmd.exe
// re-parses the arguments.
//
// On the unfixed code this is expected to fail (either Launch/Start cannot
// start the .CMD directly, or the space-containing argument is split by the
// cmd.exe second parse). The fork Windows Actions run captures that RED shape;
// the permanent regression test replaces this probe once the fix is in.
func TestWindowsProbeCmdBatchArgBoundary(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// Mirror "C:\Program Files\nodejs": a launch path containing a space.
	spaceDir := filepath.Join(dir, "Program Files")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(spaceDir, "args-marker.txt")
	// Uppercase .CMD extension exactly as PATHEXT preserves it on the reporter's machine.
	cmdPath := filepath.Join(spaceDir, "probe-npx.CMD")

	// The batch script writes each de-quoted argument (%~n) and the raw tail to
	// the marker so the test can see whether "exit 0" survives as one argv.
	script := "@echo off\r\n" +
		"setlocal\r\n" +
		"> \"" + marker + "\" echo RAW=%*\r\n" +
		">> \"" + marker + "\" echo ARG1=[%~1]\r\n" +
		">> \"" + marker + "\" echo ARG2=[%~2]\r\n" +
		">> \"" + marker + "\" echo ARG3=[%~3]\r\n" +
		">> \"" + marker + "\" echo ARG4=[%~4]\r\n" +
		">> \"" + marker + "\" echo ARG5=[%~5]\r\n" +
		">> \"" + marker + "\" echo ARG6=[%~6]\r\n" +
		"exit /b 0\r\n"
	if err := os.WriteFile(cmdPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Mirror npxPrepareArgs(spec.Args) for
	// `npx -y @agentclientprotocol/claude-agent-acp@latest`.
	args := []string{
		"-y",
		"--package=@agentclientprotocol/claude-agent-acp@latest",
		"--call",
		"exit 0",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	proc, err := Launch(ctx, LaunchConfig{
		Command:          cmdPath,
		Executable:       cmdPath,
		Args:             args,
		Dir:              spaceDir,
		Env:              os.Environ(),
		DisableTransport: true,
	})
	if err != nil {
		t.Fatalf("probe: Launch(.CMD) returned error (batch start boundary): %v", err)
	}

	select {
	case <-proc.Done():
	case <-time.After(45 * time.Second):
		_ = proc.Shutdown(ctx)
		t.Fatal("probe: .CMD process did not exit within 45s")
	}
	waitErr := proc.Wait()

	markerBytes, readErr := os.ReadFile(marker)
	if readErr != nil {
		t.Fatalf("probe: read marker %q: %v (waitErr=%v)", marker, readErr, waitErr)
	}
	markerText := string(markerBytes)
	t.Logf("probe marker output:\n%s", markerText)
	t.Logf("probe wait error: %v", waitErr)

	if waitErr != nil {
		t.Errorf("probe: batch process exited with error: %v", waitErr)
	}
	// The fourth argv is the single space-containing value "exit 0"; cmd.exe's
	// second parse must not split it into "exit" and "0".
	if !strings.Contains(markerText, "ARG4=[exit 0]") {
		t.Errorf("probe: space-containing argument was not preserved as one argv; marker:\n%s", markerText)
	}
}
