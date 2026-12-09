// SPDX-License-Identifier: AGPL-3.0-or-later

package unifi

import (
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The regular expressions the scanners in scan.go replace; the scanners
// must agree with them on every input.
var (
	refDeviceHost = regexp.MustCompile(`^([A-Za-z0-9_\-\.]+),([0-9a-fA-F]{12}),(v?[0-9][^:\s]*):?$`)
	refTag        = regexp.MustCompile(`^([A-Za-z0-9_\-\.\/\(\)#]+?)(?:\[(\d+)\])?:(?:\s|$)`)
	refKernTS     = regexp.MustCompile(`^\[\s*\d+\.\d+\]\s*`)
	refFWTag      = regexp.MustCompile(`\[([^\[\]\s]+)\]\s*(?:DESCR=|IN=)`)
	refCEFKey     = regexp.MustCompile(`(?:^|\s)([A-Za-z0-9_\.]+)=`)
)

// refParseKV is the previous map based implementation of scanKV.
func refParseKV(s string) map[string]string {
	out := map[string]string{}
	var flags []string
	i := 0
	for i < len(s) {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		if i >= len(s) {
			break
		}
		j := i
		for j < len(s) && s[j] != '=' && s[j] != ' ' {
			j++
		}
		key := s[i:j]
		if j >= len(s) || s[j] == ' ' {
			if key != "" {
				flags = append(flags, key)
			}
			i = j
			continue
		}
		j++
		var val string
		if j < len(s) && s[j] == '"' {
			end := strings.IndexByte(s[j+1:], '"')
			if end < 0 {
				val = s[j+1:]
				j = len(s)
			} else {
				val = s[j+1 : j+1+end]
				j = j + 2 + end
			}
		} else {
			k := j
			for k < len(s) && s[k] != ' ' {
				k++
			}
			val = s[j:k]
			j = k
		}
		if _, dup := out[key]; !dup {
			out[key] = val
		}
		i = j
	}
	if len(flags) > 0 {
		out["_flags"] = strings.Join(flags, " ")
	}
	return out
}

func refSplitCEF(s string, n int) []string {
	var out []string
	var cur strings.Builder
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if len(out) == n-1 {
			out = append(out, s[i:])
			return out
		}
		switch {
		case esc:
			cur.WriteByte(c)
			esc = false
		case c == '\\':
			esc = true
		case c == '|':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	out = append(out, cur.String())
	return out
}

func refParseCEFExt(s string) map[string]string {
	out := map[string]string{}
	idx := refCEFKey.FindAllStringSubmatchIndex(s, -1)
	for i, m := range idx {
		key := s[m[2]:m[3]]
		start := m[3] + 1
		end := len(s)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		if start > end {
			continue
		}
		v := strings.TrimSpace(s[start:end])
		v = strings.NewReplacer(`\=`, "=", `\\`, `\`, `\n`, "\n", `\r`, "").Replace(v)
		out[key] = v
	}
	return out
}

// samples builds random strings from an alphabet rich in the characters
// the patterns care about, plus the corpus and hand-picked edge cases.
func samples(t *testing.T) []string {
	t.Helper()
	out := []string{"", " ", ":", "[", "]", "a:", "a: ", "a:x", "a[1]:", "a[1]: x", "a[]:", "a[x]:", "[1.2]", "[ 1.2]  x", "[1.]", "[.2]",
		"U7PG2,f09fc2aabbcc,v6.5.28.14491:", "U7PG2,f09fc2aabbcc,v6.5.28.14491", "U7PG2,f09fc2aabbcc,6", "U7PG2,f09fc2aabbcc,v", "U7PG2,f09fc2aabbcc,v6::",
		"a,f09fc2aabbcc,v6 x", ",f09fc2aabbcc,1", "a,f09fc2aabbc,1", "a,b,f09fc2aabbcc,1", "U7,F09FC2AABBCC,1\t", "x [A-B] IN=", "[A] DESCR=x [B] IN=", "[A]  \tIN=", "[] IN=", "[[A] IN=",
		"a=b", "=b", "a=", "a b c=d", "k=\"q v\" x", "k=\"unterminated", "SYN ACK k=v PSH", "a=1 a=2", "_flags=x", "_flags=x SYN",
		`a|b\|c|d\\e|f|g|h|i|j`, `x\`, `a=b\=c d=e`, `a=b\\ c=d\n`, " a=b", "a.b_c=1  d=2", "é=1 a=2", "a=b=c d"}
	for _, v := range benchCorpus {
		out = append(out, v)
	}
	alpha := []byte("aZ09_-./()#,:[]= \t\\|\"vVfF1.\xc3\xa9DESCRIN")
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		n := r.IntN(24)
		b := make([]byte, n)
		for i := range b {
			b[i] = alpha[r.IntN(len(alpha))]
		}
		out = append(out, string(b))
		// Also random tails on realistic prefixes.
		out = append(out, "U6,245a4c112233,"+string(b), "kernel"+string(b), "[WAN-D-1]"+string(b)+"IN=x", "[ 12.5]"+string(b))
	}
	return out
}

func TestScannersMatchRegexps(t *testing.T) {
	for _, s := range samples(t) {
		model, mac, ver, ok := matchDeviceHost(s)
		if m := refDeviceHost.FindStringSubmatch(s); (m != nil) != ok || (ok && (m[1] != model || m[2] != mac || m[3] != ver)) {
			t.Fatalf("deviceHost(%q) = %q %q %q %v, regexp %q", s, model, mac, ver, ok, m)
		}
		app, pid, end, ok := matchTag(s)
		if m := refTag.FindStringSubmatchIndex(s); (m != nil) != ok {
			t.Fatalf("tag(%q) = %v, regexp %v", s, ok, m)
		} else if ok {
			wantPID := ""
			if m[4] >= 0 {
				wantPID = s[m[4]:m[5]]
			}
			if app != s[m[2]:m[3]] || pid != wantPID || end != m[1] {
				t.Fatalf("tag(%q) = %q %q %d, regexp %v", s, app, pid, end, m)
			}
		}
		if got, want := trimKernTS(s), refKernTS.ReplaceAllString(s, ""); got != want {
			t.Fatalf("kernTS(%q) = %q, want %q", s, got, want)
		}
		st, en, ok := findFWTag(s)
		if m := refFWTag.FindStringSubmatchIndex(s); (m != nil) != ok || (ok && (m[2] != st || m[3] != en)) {
			t.Fatalf("fwTag(%q) = %d %d %v, regexp %v", s, st, en, ok, m)
		}
		if got, want := normalizeSpace(s), strings.Join(strings.Fields(s), " "); got != want {
			t.Fatalf("normalizeSpace(%q) = %q, want %q", s, got, want)
		}
		kv, flags := scanKV(nil, s)
		ref := refParseKV(s)
		if flags != ref["_flags"] && !(flags == "" && kv.get("_flags") == ref["_flags"]) {
			t.Fatalf("scanKV(%q) flags %q, want %q", s, flags, ref["_flags"])
		}
		for k, v := range ref {
			if k != "_flags" && kv.get(k) != v {
				t.Fatalf("scanKV(%q)[%q] = %q, want %q", s, k, kv.get(k), v)
			}
		}
		for _, p := range kv {
			if _, ok := ref[p.k]; !ok {
				t.Fatalf("scanKV(%q) extra key %q", s, p.k)
			}
		}
		if got, want := splitCEF(s, 8), refSplitCEF(s, 8); !slices.Equal(got, want) {
			t.Fatalf("splitCEF(%q) = %q, want %q", s, got, want)
		}
		if got, want := parseCEFExt(s), refParseCEFExt(s); !maps.Equal(got, want) {
			t.Fatalf("parseCEFExt(%q) = %q, want %q", s, got, want)
		}
	}
}

func TestMayHaveLink(t *testing.T) {
	for _, s := range append(samples(t), "Port 1 LINK UP", "lInK down 3", "linK up", "linkup", "xlink up") {
		if reLink.MatchString(s) && !mayHaveLink(s) {
			t.Fatalf("mayHaveLink(%q) = false, but reLink matches", s)
		}
	}
}
