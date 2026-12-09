//go:build windows

package subprocess

// G2 matrix round 3: whitespace parity sharp cases + percent experiment.
// Evidence-only.

import (
	"encoding/json"
	"os/exec"
	"sort"
	"strings"
	"testing"
)

func probeG1c(s string, protectPct bool) string {
	base := s
	if protectPct {
		base = strings.ReplaceAll(base, "%", "%%")
	}
	c := probeCRT2(base)
	out := make([]byte, 0, len(c)+8)
	q := false
	i := 0
	isSpec := func(ch byte) bool {
		return probeCmdMeta[ch] || ch == ' ' || ch == '\t'
	}
	for i < len(c) {
		ch := c[i]
		if ch == '"' {
			q = !q
			out = append(out, ch)
			i++
			continue
		}
		if isSpec(ch) && !q {
			st := i
			for i < len(c) && isSpec(c[i]) {
				i++
			}
			k := 0
			for len(out)-1-k >= 0 && out[len(out)-1-k] == '\\' {
				k++
			}
			for j := 0; j < k; j++ {
				out = append(out, '\\')
			}
			out = append(out, '"')
			out = append(out, c[st:i]...)
			out = append(out, '"')
			continue
		}
		out = append(out, ch)
		i++
	}
	return string(out)
}

func probeMatrix3Inputs() []string {
	return []string{
		`a"b c`,
		`a "b c"`,
		`x" y" z`,
		`"a b" c`,
		`a"b c&d`,
		`{"a b":"x y&z"}`,
		`say "hi there" now`,
		`tail "quote" end`,
		`%PATH%`,
		`a%VAR%b`,
		`100%`,
		`%%literal`,
	}
}

func TestProbeG2Matrix3(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("node unavailable: %v", err)
	}
	encoders := map[string]func(string) string{
		"G1b":      func(s string) string { return probeG1b(s) },
		"G1c":      func(s string) string { return probeG1c(s, false) },
		"G1c_pct":  func(s string) string { return probeG1c(s, true) },
	}
	names := make([]string, 0, len(encoders))
	for n := range encoders {
		names = append(names, n)
	}
	sort.Strings(names)
	inputs := probeMatrix3Inputs()
	pass := map[string]int{}
	for _, name := range names {
		enc := encoders[name]
		for idx, in := range inputs {
			dir := t.TempDir()
			cmdPath, rawPath, argvPath := writeMatrixBatch(t, dir)
			token := enc(in)
			raw, argv, stderr := runMatrixToken(t, cmdPath, rawPath, argvPath, token)
			argvOK := len(argv) == 1 && argv[0] == in
			if argvOK {
				pass[name]++
			}
			status := "FAIL"
			if argvOK {
				status = "OK"
			}
			argvJSON, _ := json.Marshal(argv)
			t.Logf("M3|%s|%02d|%s|in=%q|token=%q|argv=%s|raw=%q|err=%q",
				name, idx, status, in, token, string(argvJSON), raw, truncateProbe(stderr, 160))
		}
	}
	for _, name := range names {
		t.Logf("M3SUMMARY|%s|pass=%d/%d", name, pass[name], len(inputs))
	}
}
