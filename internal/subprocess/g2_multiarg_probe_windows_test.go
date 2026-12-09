//go:build windows

package subprocess

// Multi-argument cross-state probe for compozy/compozy#2187 F3. Evidence only.
// Tests whether cmd's global quote state carries between arguments and whether
// parity-balanced per-argument encodings keep every argv element intact.

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
)

func writeMultiArgBatch(t *testing.T, dir string) (cmdPath, argvPath string) {
	t.Helper()
	spaceDir := filepath.Join(dir, "Program Files")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	argvPath = filepath.Join(dir, "argv.json")
	jsPath := filepath.Join(spaceDir, "args-echo.js")
	js := "const fs=require('fs');" +
		"fs.writeFileSync(process.env.ROACH_MULTI_ARGV, JSON.stringify(process.argv.slice(2)));"
	if err := os.WriteFile(jsPath, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	cmdPath = filepath.Join(spaceDir, "multi.CMD")
	bat := "@echo off\r\n" +
		"node \"" + jsPath + "\" %*\r\n" +
		"exit /b 0\r\n"
	if err := os.WriteFile(cmdPath, []byte(bat), 0o755); err != nil {
		t.Fatal(err)
	}
	return cmdPath, argvPath
}

func runMultiArg(t *testing.T, cmdPath, argvPath string, tokens []string) ([]string, string) {
	t.Helper()
	cmdExe := `C:\Windows\System32\cmd.exe`
	batchToken := `"` + cmdPath + `"`
	inner := batchToken
	for _, tok := range tokens {
		inner += " " + tok
	}
	line := cmdExe + ` /d /s /c "` + inner + `"`

	cmd := exec.Command(cmdExe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
	cmd.Dir = filepath.Dir(cmdPath)
	cmd.Env = append(os.Environ(), "ROACH_MULTI_ARGV="+argvPath)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	cmd.Stdout = &errBuf
	runErr := cmd.Run()

	var argv []string
	if ab, err := os.ReadFile(argvPath); err == nil {
		_ = json.Unmarshal(ab, &argv)
	}
	errText := errBuf.String()
	if runErr != nil {
		errText += " || " + runErr.Error()
	}
	return argv, errText
}

func rawQuoteParity(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			n++
		}
	}
	return n & 1
}

// balanceEven appends a bare quote when the token has odd raw-quote parity,
// doubling a trailing backslash run first so the added quote is a delimiter.
func balanceEven(tok string) string {
	if rawQuoteParity(tok) == 0 {
		return tok
	}
	k := 0
	for k < len(tok) && tok[len(tok)-1-k] == '\\' {
		k++
	}
	var b strings.Builder
	b.Grow(len(tok) + k + 1)
	b.WriteString(tok)
	for j := 0; j < k; j++ {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

func probeMultiCases() [][]string {
	return [][]string{
		{`a"b`, `--url=https://host/?a=1&b=2`},
		{`a"b`, `second`},
		{`{"url":"https://host/?a=1&b=2"}`, `--next=x&y`},
		{`first`, `a"b`, `third&fourth`},
		{`a"b`, `c"d`, `e&f`},
		{`-y`, `--package=@x/y@1`, `--call`, `exit 0`},
		{`say "hi"`, `--url=https://h/?a=1&b=2`},
		{`C:\Program Files\app`, `a"b&c`, `z|y`},
		{`odd"quote`, `  `, `tail`},
	}
}

func TestProbeMultiArg(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("node unavailable: %v", err)
	}

	encoders := map[string]func(string) string{
		"P0_prod":        quoteWindowsCommandToken,
		"P1_prod_balance": func(s string) string { return balanceEven(quoteWindowsCommandToken(s)) },
		"P2_crt_balance": func(s string) string {
			return balanceEven(windowsCRTEscape(s, true))
		},
		"P3_parity_balance": func(s string) string {
			return balanceEven(windowsParityGroup(windowsCRTEscape(s, false)))
		},
	}
	names := make([]string, 0, len(encoders))
	for n := range encoders {
		names = append(names, n)
	}
	sort.Strings(names)
	cases := probeMultiCases()

	pass := map[string]int{}
	for _, name := range names {
		enc := encoders[name]
		for ci, rawArgs := range cases {
			dir := t.TempDir()
			cmdPath, argvPath := writeMultiArgBatch(t, dir)
			tokens := make([]string, len(rawArgs))
			for ai, a := range rawArgs {
				tokens[ai] = enc(a)
			}
			argv, errText := runMultiArg(t, cmdPath, argvPath, tokens)
			wantJSON, _ := json.Marshal(rawArgs)
			gotJSON, _ := json.Marshal(argv)
			ok := reflectDeepEqual(argv, rawArgs)
			if ok {
				pass[name]++
			}
			status := "FAIL"
			if ok {
				status = "OK"
			}
			t.Logf("M4|%s|C%02d|%s|want=%s|got=%s|tokens=%v|err=%q",
				name, ci, status, string(wantJSON), string(gotJSON), tokens, m4Truncate(errText, 200))
		}
	}
	for _, name := range names {
		t.Logf("M4SUMMARY|%s|pass=%d/%d", name, pass[name], len(cases))
	}
}

func reflectDeepEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func m4Truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n]
	}
	return s
}
