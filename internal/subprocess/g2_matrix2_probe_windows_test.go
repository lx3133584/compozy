//go:build windows

package subprocess

// G2 matrix round 2: parity-correct quote grouping candidates. Evidence-only.

import (
	"encoding/json"
	"os/exec"
	"sort"
	"strings"
	"testing"
)

// probeCRT2 is the faithful Go EscapeArg body (no cmd meta forcing).
func probeCRT2(s string) string {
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

var probeCmdMeta = map[byte]bool{
	'&': true, '|': true, '<': true, '>': true, '^': true, '(': true, ')': true,
}

// probeG1b is the parity grouping implementation: wrap each cmd metacharacter
// run that is currently outside cmd quotes in a pair of CRT-neutral quotes.
func probeG1b(s string) string {
	c := probeCRT2(s)
	out := make([]byte, 0, len(c)+8)
	q := false
	i := 0
	for i < len(c) {
		ch := c[i]
		if ch == '"' {
			q = !q
			out = append(out, ch)
			i++
			continue
		}
		if probeCmdMeta[ch] && !q {
			start := i
			for i < len(c) && probeCmdMeta[c[i]] {
				i++
			}
			// Double a trailing run of backslashes in out so the inserted opening
			// quote is a CRT delimiter, not an escaped quote.
			k := 0
			for len(out)-1-k >= 0 && out[len(out)-1-k] == '\\' {
				k++
			}
			if k > 0 {
				for j := 0; j < k; j++ {
					out = append(out, '\\')
				}
			}
			out = append(out, '"')
			out = append(out, c[start:i]...)
			out = append(out, '"')
			continue
		}
		out = append(out, ch)
		i++
	}
	return string(out)
}

// probeD2 doubles cmd carets before CRT encoding.
func probeD2(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if probeCmdMeta[s[i]] {
			b.WriteByte('^')
			b.WriteByte('^')
		}
		b.WriteByte(s[i])
	}
	return probeCRT2(b.String())
}

// probeD3 caret-escape once after CRT (state-aware not done here; global).
func probeD3(s string) string {
	c := probeCRT2(s)
	var b strings.Builder
	for i := 0; i < len(c); i++ {
		if probeCmdMeta[c[i]] {
			b.WriteByte('^')
		}
		b.WriteByte(c[i])
	}
	return b.String()
}

func probeMatrix2Inputs() []string {
	return append(probeMatrixInputs(),
		`a\&b`,
		`a\\&b`,
		`a\"&b`,
		`x&y"z`,
		`"onlyquote"&tail`,
		`pre&mid"q"post&end`,
		`tab	here&x`,
		`multi&&amp`,
		`a|b&c<d>`,
		`%PATH%`,
		`100% done & 50%`,
	)
}

func TestProbeG2Matrix2(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("node unavailable: %v", err)
	}
	encoders := map[string]func(string) string{
		"G1b_parity": probeG1b,
		"D2_dblcaret_crt": probeD2,
		"D3_crt_caret":    probeD3,
		"E0_current":      func(s string) string { return quoteWindowsCommandToken(s) },
		"E1_crt":          probeCRT2,
	}
	names := make([]string, 0, len(encoders))
	for n := range encoders {
		names = append(names, n)
	}
	sort.Strings(names)
	inputs := probeMatrix2Inputs()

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
			t.Logf("M2|%s|%02d|%s|in=%q|token=%q|argv=%s|raw=%q|err=%q",
				name, idx, status, in, token, string(argvJSON), raw, truncateProbe(stderr, 200))
		}
	}
	for _, name := range names {
		t.Logf("M2SUMMARY|%s|pass=%d/%d", name, pass[name], len(inputs))
	}
}
