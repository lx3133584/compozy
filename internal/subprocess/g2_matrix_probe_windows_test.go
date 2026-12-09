//go:build windows

package subprocess

// G2 double-layer escaping matrix probe. Evidence-only branch; not part of the
// eventual PR. For every candidate encoder and every adversarial argument it
// runs the real chain shaped exactly like production:
//
//	Go SysProcAttr.CmdLine -> cmd.exe /d /s /c "<outer>" -> probe.CMD
//	  -> node args-echo.js %* -> process.argv (CRT truth)
//
// It also records RAW=%* (the post-first-cmd-parse tail) so the two cmd parse
// layers can be distinguished from the final CRT decode.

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

// ---- candidate encoders (each returns the token placed in the inner line) ----

// probeCRT is the faithful Go syscall appendEscapeArg algorithm.
func probeCRT(s string) string {
	if s == "" {
		return `""`
	}
	needsBackslash := false
	hasSpace := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\\':
			needsBackslash = true
		case ' ', '\t':
			hasSpace = true
		}
	}
	if !needsBackslash && !hasSpace {
		return s
	}
	if !needsBackslash {
		return `"` + s + `"`
	}
	var b strings.Builder
	if hasSpace {
		b.WriteByte('"')
	}
	slashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		default:
			slashes = 0
		case '\\':
			slashes++
		case '"':
			for ; slashes > 0; slashes-- {
				b.WriteByte('\\')
			}
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	if hasSpace {
		for ; slashes > 0; slashes-- {
			b.WriteByte('\\')
		}
		b.WriteByte('"')
	}
	return b.String()
}

func probeCaretMeta(s string, escapePercent bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '&', '|', '<', '>', '^', '(', ')':
			b.WriteByte('^')
			b.WriteByte(c)
		case '%':
			if escapePercent {
				b.WriteByte('^')
			}
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func probeCandidates() map[string]func(string) string {
	return map[string]func(string) string{
		"E0_current": func(s string) string { return quoteWindowsCommandToken(s) },
		"E1_crt":     probeCRT,
		"E2_caret":   func(s string) string { return probeCaretMeta(s, false) },
		"E3_caret_then_crt": func(s string) string {
			return probeCRT(probeCaretMeta(s, false))
		},
		"E4_crt_then_caret": func(s string) string {
			return probeCaretMeta(probeCRT(s), false)
		},
		"E5_caret_pct_then_crt": func(s string) string {
			return probeCRT(probeCaretMeta(s, true))
		},
		// Always outer-quote, CRT-escape inner quotes, and caret-escape meta too.
		"E6_quote_crt_caret": func(s string) string {
			inner := probeCRT(s)
			// probeCRT already adds outer quotes only when needed; force a pair
			// around the CRT body and caret-escape meta inside.
			body := strings.TrimPrefix(strings.TrimSuffix(inner, `"`), `"`)
			body = probeCaretMeta(body, false)
			return `"` + body + `"`
		},
		// Caret-escape meta on the raw arg, then wrap EVERYTHING in CRT quotes
		// with quote escaping (two-stage, outer always).
		"E7_caret_raw_forcequote": func(s string) string {
			return probeCRT(`"` + probeCaretMeta(s, false) + `"`)
		},
	}
}

func probeMatrixInputs() []string {
	return []string{
		"hello",
		"exit 0",
		"a&b",
		"--url=https://host/?a=1&b=2",
		`say "hi"`,
		`{"url":"https://host/?a=1&b=2"}`,
		`a"b&c`,
		`a\"b`,
		`C:\dir\`,
		`C:\x\"q"&y`,
		"a|b",
		"(a)",
		"a^b",
		"100%",
		`{"a b":"x&y","c":1}`,
	}
}

func writeMatrixBatch(t *testing.T, dir string) (cmdPath, rawPath, argvPath string) {
	t.Helper()
	spaceDir := filepath.Join(dir, "Program Files")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rawPath = filepath.Join(dir, "raw.txt")
	argvPath = filepath.Join(dir, "argv.json")
	jsPath := filepath.Join(spaceDir, "args-echo.js")
	js := "const fs=require('fs');" +
		"fs.writeFileSync(process.env.ROACH_MATRIX_ARGV, JSON.stringify(process.argv.slice(2)));"
	if err := os.WriteFile(jsPath, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	cmdPath = filepath.Join(spaceDir, "matrix.CMD")
	bat := "@echo off\r\n" +
		"> \"" + rawPath + "\" echo RAW=%*\r\n" +
		"node \"" + jsPath + "\" %*\r\n" +
		"exit /b 0\r\n"
	if err := os.WriteFile(cmdPath, []byte(bat), 0o755); err != nil {
		t.Fatal(err)
	}
	return cmdPath, rawPath, argvPath
}

func runMatrixToken(t *testing.T, cmdPath, rawPath, argvPath, token string) (raw string, argv []string, stderr string) {
	t.Helper()
	cmdExe := `C:\Windows\System32\cmd.exe`
	batchToken := quoteWindowsCommandToken(cmdPath)
	line := cmdExe + ` /d /s /c "` + batchToken + ` ` + token + `"`

	cmd := exec.Command(cmdExe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
	cmd.Dir = filepath.Dir(cmdPath)
	cmd.Env = append(os.Environ(), "ROACH_MATRIX_ARGV="+argvPath)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	cmd.Stdout = &errBuf
	if err := cmd.Run(); err != nil {
		stderr = errBuf.String() + " || run err: " + err.Error()
	}
	if rb, err := os.ReadFile(rawPath); err == nil {
		raw = strings.TrimSpace(string(rb))
	}
	if ab, err := os.ReadFile(argvPath); err == nil {
		_ = json.Unmarshal(ab, &argv)
	}
	return raw, argv, stderr
}

func TestProbeG2Matrix(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("node unavailable: %v", err)
	}
	encoders := probeCandidates()
	names := make([]string, 0, len(encoders))
	for n := range encoders {
		names = append(names, n)
	}
	sort.Strings(names)
	inputs := probeMatrixInputs()

	for _, name := range names {
		enc := encoders[name]
		for idx, in := range inputs {
			dir := t.TempDir()
			cmdPath, rawPath, argvPath := writeMatrixBatch(t, dir)
			token := enc(in)
			raw, argv, stderr := runMatrixToken(t, cmdPath, rawPath, argvPath, token)
			argvOK := len(argv) == 1 && argv[0] == in
			status := "FAIL"
			if argvOK {
				status = "OK"
			}
			argvJSON, _ := json.Marshal(argv)
			t.Logf("MATRIX|%s|%02d|%s|in=%q|token=%q|argvOK=%v|argv=%s|raw=%q|stderr=%q",
				name, idx, status, in, token, argvOK, string(argvJSON), raw, truncateProbe(stderr, 300))
		}
	}
}

func truncateProbe(s string, n int) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n]
	}
	return s
}
