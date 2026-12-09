//go:build windows

package subprocess

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// This file is the Windows-only evidence probe for compozy/compozy#2176.
// It is not part of the permanent regression suite; the permanent tests are
// the cross-platform table tests in windows_batch_command_test.go plus a
// Windows fixture test kept with the fix branch. The probe runs on the
// maintainer's fork via .github/workflows/roach-2176-probe.yml on
// windows-latest to capture the real cmd.exe behavior that Linux cannot show.

// probeBatchArgs mirrors npxPrepareArgs for
// `npx -y @agentclientprotocol/claude-agent-acp@latest`.
func probeBatchArgs() []string {
	return []string{
		"-y",
		"--package=@agentclientprotocol/claude-agent-acp@latest",
		"--call",
		"exit 0",
	}
}

// writeProbeBatch creates an uppercase-extension .CMD fixture inside a
// "Program Files" directory (mirroring C:\Program Files\nodejs\npx.CMD).
// The batch records RAW=%* and each de-quoted argument (%~n) into a marker
// file at the (space-free) temp root.
func writeProbeBatch(t *testing.T, dir string) (cmdPath string, marker string) {
	t.Helper()

	spaceDir := filepath.Join(dir, "Program Files")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(dir, "args-marker.txt")
	cmdPath = filepath.Join(spaceDir, "probe-npx.CMD")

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
	return cmdPath, marker
}

func readProbeMarker(t *testing.T, marker string) string {
	t.Helper()
	bytes, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("probe: read marker %q: %v", marker, err)
	}
	return string(bytes)
}

func waitProbeProcess(t *testing.T, proc interface {
	Done() <-chan struct{}
	Wait() error
	Shutdown(context.Context) error
}, ctx context.Context) error {
	t.Helper()
	select {
	case <-proc.Done():
	case <-time.After(45 * time.Second):
		_ = proc.Shutdown(ctx)
		t.Fatal("probe: process did not exit within 45s")
	}
	return proc.Wait()
}

// TestWindowsProbeCmdBatchArgBoundary drives the production Launch boundary
// with the same argument shape as the npx warm-up. On the unfixed code this
// fails with the batch path truncated at the space ("...\Program' is not
// recognized"); with the batch shaping fix every argument must survive and
// ARG4 must be the single value "exit 0".
func TestWindowsProbeCmdBatchArgBoundary(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cmdPath, marker := writeProbeBatch(t, dir)
	args := probeBatchArgs()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	proc, err := Launch(ctx, LaunchConfig{
		Command:          cmdPath,
		Executable:       cmdPath,
		Args:             args,
		Dir:              filepath.Dir(cmdPath),
		Env:              os.Environ(),
		DisableTransport: true,
	})
	if err != nil {
		t.Fatalf("probe: Launch(.CMD) returned error: %v", err)
	}

	waitErr := waitProbeProcess(t, proc, ctx)
	markerText := readProbeMarker(t, marker)
	t.Logf("probe Launch marker output:\n%s", markerText)
	t.Logf("probe Launch wait error: %v", waitErr)

	if waitErr != nil {
		t.Errorf("probe: batch process exited with error: %v", waitErr)
	}
	for _, want := range []string{
		"ARG1=[-y]",
		"ARG2=[--package=@agentclientprotocol/claude-agent-acp@latest]",
		"ARG3=[--call]",
		"ARG4=[exit 0]",
	} {
		if !strings.Contains(markerText, want) {
			t.Errorf("probe: marker missing %q; marker:\n%s", want, markerText)
		}
	}
}

// TestWindowsProbeShapedCommandLine verifies the exact raw command line built
// by windowsBatchLaunchCommand works under real cmd.exe when supplied through
// SysProcAttr.CmdLine, independently of the Launch integration.
func TestWindowsProbeShapedCommandLine(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cmdPath, marker := writeProbeBatch(t, dir)
	args := probeBatchArgs()

	cmdExe, commandLine := windowsBatchLaunchCommand(cmdPath, args, os.Getenv("SystemRoot"))
	t.Logf("probe shaped command line: %s", commandLine)

	cmd := exec.Command(cmdExe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: commandLine}
	cmd.Dir = filepath.Dir(cmdPath)
	cmd.Env = os.Environ()
	var stderr strings.Builder
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("probe: shaped cmd.Start failed: %v (stderr=%s)", err, stderr.String())
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("probe: shaped batch exited with error: %v (stderr=%s)", err, stderr.String())
		}
	case <-time.After(45 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("probe: shaped process did not exit within 45s")
	}

	markerText := readProbeMarker(t, marker)
	t.Logf("probe shaped marker output:\n%s", markerText)
	if !strings.Contains(markerText, "ARG4=[exit 0]") {
		t.Fatalf("probe: shaped command line did not preserve \"exit 0\" as one argv; marker:\n%s", markerText)
	}
}
