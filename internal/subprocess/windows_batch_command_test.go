package subprocess

import (
	"strings"
	"testing"
)

func TestIsWindowsBatchFile(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		path string
		want bool
	}{
		{"uppercase CMD under Program Files", `C:\Program Files\nodejs\npx.CMD`, true},
		{"lowercase cmd", `C:\Program Files\nodejs\npx.cmd`, true},
		{"uppercase BAT", `D:\tools\setup.BAT`, true},
		{"cmd.exe is not a batch", `C:\Windows\System32\cmd.exe`, false},
		{"no extension", `C:\Program Files\nodejs\npx`, false},
		{"dot in directory name", `C:\dir.with.dot\script.CMD`, true},
		{"dot in directory but file has no extension", `C:\foo.bar\baz`, false},
		{"unix path", `/usr/local/bin/npx`, false},
		{"forward slashes", `C:/Program Files/nodejs/npx.cmd`, true},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := isWindowsBatchFile(tc.path); got != tc.want {
				t.Fatalf("isWindowsBatchFile(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestQuoteWindowsCommandToken(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		token string
		want  string
	}{
		{"empty", "", `""`},
		{"plain flag", "-y", `-y`},
		{"package assignment with @ and =", "--package=@agentclientprotocol/claude-agent-acp@latest", `--package=@agentclientprotocol/claude-agent-acp@latest`},
		{"space containing value", "exit 0", `"exit 0"`},
		{"space containing batch path", `C:\Program Files\nodejs\npx.CMD`, `"C:\Program Files\nodejs\npx.CMD"`},
		{"embedded quote is CRT escaped", `a"b`, `"a\"b"`},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := quoteWindowsCommandToken(tc.token); got != tc.want {
				t.Fatalf("quoteWindowsCommandToken(%q) = %q, want %q", tc.token, got, tc.want)
			}
		})
	}
}

// TestWindowsBatchLaunchCommandNPXShape locks the exact raw command line used
// for the compozy#2176 warm-up invocation: an uppercase npx.CMD resolved under
// "C:\Program Files" with the single space-containing argument "exit 0".
//
// The expected line has the cmd /c tail wrapped in one extra pair of quotes;
// cmd.exe's /s quote stripping removes only that outer pair, leaving the
// batch path and "exit 0" correctly quoted.
func TestWindowsBatchLaunchCommandNPXShape(t *testing.T) {
	t.Parallel()

	batchPath := `C:\Program Files\nodejs\npx.CMD`
	args := []string{
		"-y",
		"--package=@agentclientprotocol/claude-agent-acp@latest",
		"--call",
		"exit 0",
	}

	cmdExe, commandLine := windowsBatchLaunchCommand(batchPath, args, `C:\Windows`)

	if wantCmdExe := `C:\Windows\System32\cmd.exe`; cmdExe != wantCmdExe {
		t.Fatalf("cmdExe = %q, want %q", cmdExe, wantCmdExe)
	}

	wantLine := `C:\Windows\System32\cmd.exe /d /s /c "` +
		`"C:\Program Files\nodejs\npx.CMD" -y ` +
		`--package=@agentclientprotocol/claude-agent-acp@latest --call "exit 0""`
	if commandLine != wantLine {
		t.Fatalf("commandLine mismatch:\n got: %s\nwant: %s", commandLine, wantLine)
	}

	// Structural invariants that the Windows fixture test exercises end to end.
	if !strings.HasSuffix(commandLine, `"exit 0""`) {
		t.Fatalf("command line must end with the quoted space argument plus the outer quote: %s", commandLine)
	}
	if !strings.Contains(commandLine, `/d /s /c ""`) {
		t.Fatalf("command line must open the doubled outer/inner quote after /c: %s", commandLine)
	}
}

func TestWindowsBatchLaunchCommandSystemRootDefaultsAndTrims(t *testing.T) {
	t.Parallel()

	if cmdExe, _ := windowsBatchLaunchCommand(`C:\npx.CMD`, nil, ""); cmdExe != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("empty SystemRoot cmdExe = %q", cmdExe)
	}
	if cmdExe, _ := windowsBatchLaunchCommand(`C:\npx.CMD`, nil, `C:\Windows\`); cmdExe != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("trailing-separator SystemRoot cmdExe = %q", cmdExe)
	}
}
