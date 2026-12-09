//go:build windows

package subprocess

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// This file is the Windows-only evidence probe for compozy/compozy#2176.
// It lives only on the probe branch and is not part of the eventual PR.
// The permanent regression test uses the same RAW-argument assertion shape
// without depending on Node.js.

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

// writeEchoBatch creates an uppercase-extension .CMD fixture inside a
// "Program Files" directory (mirroring C:\Program Files\nodejs\npx.CMD).
// The batch records RAW=%* (the exact raw tail that a real npm .CMD shim
// forwards to node) plus the de-quoted positional %~n values for diagnosis.
func writeEchoBatch(t *testing.T, dir string) (cmdPath string, marker string) {
	t.Helper()

	spaceDir := filepath.Join(dir, "Program Files")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(dir, "echo-marker.txt")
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

// writeNodeArgvBatch creates a .CMD that forwards %* to a small Node helper,
// exactly like the npm npx.CMD shim forwards to npx-cli.js. The helper writes
// process.argv.slice(2) as JSON to the path in ROACH_PROBE_MARKER, giving the
// CRT-parsed argv truth that the real adapter receives.
func writeNodeArgvBatch(t *testing.T, dir string) (cmdPath string, argvMarker string) {
	t.Helper()

	spaceDir := filepath.Join(dir, "Program Files")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	argvMarker = filepath.Join(dir, "node-argv.json")
	jsPath := filepath.Join(spaceDir, "args-echo.js")
	js := "const fs = require('fs');\n" +
		"try {\n" +
		"  fs.writeFileSync(process.env.ROACH_PROBE_MARKER, JSON.stringify(process.argv.slice(2)));\n" +
		"} catch (err) {\n" +
		"  fs.writeFileSync(process.env.ROACH_PROBE_MARKER, 'ERROR:' + (err && err.message));\n" +
		"}\n"
	if err := os.WriteFile(jsPath, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}

	cmdPath = filepath.Join(spaceDir, "probe-node.CMD")
	bat := "@echo off\r\n" +
		"node \"" + jsPath + "\" %*\r\n" +
		"exit /b %ERRORLEVEL%\r\n"
	if err := os.WriteFile(cmdPath, []byte(bat), 0o755); err != nil {
		t.Fatal(err)
	}
	return cmdPath, argvMarker
}

// launchProbeViaLaunch runs a fixture through the production Launch boundary
// and fails the test if the process does not exit cleanly.
func launchProbeViaLaunch(t *testing.T, cmdPath string, args []string, extraEnv ...string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	env := append(os.Environ(), extraEnv...)
	proc, err := Launch(ctx, LaunchConfig{
		Command:          cmdPath,
		Executable:       cmdPath,
		Args:             args,
		Dir:              filepath.Dir(cmdPath),
		Env:              env,
		DisableTransport: true,
	})
	if err != nil {
		t.Fatalf("probe: Launch(%s) returned error: %v", filepath.Base(cmdPath), err)
	}

	select {
	case <-proc.Done():
	case <-time.After(45 * time.Second):
		_ = proc.Shutdown(ctx)
		t.Fatalf("probe: %s did not exit within 45s", filepath.Base(cmdPath))
	}
	if waitErr := proc.Wait(); waitErr != nil {
		t.Fatalf("probe: %s exited with error: %v", filepath.Base(cmdPath), waitErr)
	}
}

func readProbeFile(t *testing.T, path string) string {
	t.Helper()
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("probe: read %q: %v", path, err)
	}
	return string(bytes)
}

// TestWindowsProbeLaunchRawArgs asserts the raw %* tail preserved by the
// shaped launch. This is the same text the real npx.CMD shim forwards to
// node; cmd's %~n positionals split on '=' and are not the right oracle.
func TestWindowsProbeLaunchRawArgs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cmdPath, marker := writeEchoBatch(t, dir)
	launchProbeViaLaunch(t, cmdPath, probeBatchArgs())

	markerText := readProbeFile(t, marker)
	t.Logf("probe RAW marker output:\n%s", markerText)

	wantRaw := `RAW=-y --package=@agentclientprotocol/claude-agent-acp@latest --call "exit 0"`
	if !strings.Contains(markerText, wantRaw) {
		t.Fatalf("probe: raw %%* tail mismatch; want line %q; marker:\n%s", wantRaw, markerText)
	}
}

// TestWindowsProbeNodeArgvTruth is the end-to-end oracle for the real shim
// chain: shaped cmd.exe -> fixture .CMD -> node helper -> process.argv.
func TestWindowsProbeNodeArgvTruth(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("probe: node not available on PATH, skipping argv oracle: %v", err)
	}

	dir := t.TempDir()
	cmdPath, argvMarker := writeNodeArgvBatch(t, dir)
	launchProbeViaLaunch(t, cmdPath, probeBatchArgs(), "ROACH_PROBE_MARKER="+argvMarker)

	raw := readProbeFile(t, argvMarker)
	t.Logf("probe node argv JSON: %s", raw)
	if strings.HasPrefix(raw, "ERROR:") {
		t.Fatalf("probe: node helper failed: %s", raw)
	}

	var argv []string
	if err := json.Unmarshal([]byte(raw), &argv); err != nil {
		t.Fatalf("probe: node helper wrote invalid JSON %q: %v", raw, err)
	}

	want := []string{
		"-y",
		"--package=@agentclientprotocol/claude-agent-acp@latest",
		"--call",
		"exit 0",
	}
	if !reflect.DeepEqual(argv, want) {
		t.Fatalf("probe: node process.argv = %#v, want %#v", argv, want)
	}
}
