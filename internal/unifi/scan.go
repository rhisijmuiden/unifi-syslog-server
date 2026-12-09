// SPDX-License-Identifier: AGPL-3.0-or-later

package unifi

import "strings"

// Hand-written scanners for the patterns every message goes through. They
// match exactly what the regular expressions noted above each function
// match (scan_test.go checks this), at a fraction of the cost.

// isSpaceRE reports whether c is in RE2's \s class: [\t\n\f\r ].
func isSpaceRE(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isAlnum(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// matchDeviceHost matches
//
//	^([A-Za-z0-9_\-\.]+),([0-9a-fA-F]{12}),(v?[0-9][^:\s]*):?$
//
// as sent by UniFi APs and switches: "<model>,<mac>,<firmware>".
func matchDeviceHost(h string) (model, mac, version string, ok bool) {
	c := strings.IndexByte(h, ',')
	if c <= 0 {
		return
	}
	for i := 0; i < c; i++ {
		if b := h[i]; !isAlnum(b) && b != '_' && b != '-' && b != '.' {
			return
		}
	}
	rest := h[c+1:]
	if len(rest) < 14 || rest[12] != ',' {
		return
	}
	for i := 0; i < 12; i++ {
		if !isHex(rest[i]) {
			return
		}
	}
	v := strings.TrimSuffix(rest[13:], ":")
	i := 0
	if i < len(v) && v[i] == 'v' {
		i++
	}
	if i >= len(v) || !isDigit(v[i]) {
		return
	}
	for j := i + 1; j < len(v); j++ {
		if b := v[j]; b == ':' || isSpaceRE(b) {
			return
		}
	}
	return h[:c], rest[:12], v, true
}

func isTagChar(c byte) bool {
	switch c {
	case '_', '-', '.', '/', '(', ')', '#':
		return true
	}
	return isAlnum(c)
}

// matchTag matches the syslog tag
//
//	^([A-Za-z0-9_\-\.\/\(\)#]+?)(?:\[(\d+)\])?:(?:\s|$)
//
// and returns the app, the pid and the length of the match.
func matchTag(s string) (app, pid string, end int, ok bool) {
	// The tag characters include neither '[' nor ':', so the lazy group
	// can only end where the run of tag characters ends.
	j := 0
	for j < len(s) && isTagChar(s[j]) {
		j++
	}
	if j == 0 || j >= len(s) {
		return
	}
	k := j
	if s[k] == '[' {
		d := k + 1
		for d < len(s) && isDigit(s[d]) {
			d++
		}
		if d == k+1 || d >= len(s) || s[d] != ']' {
			return
		}
		pid = s[k+1 : d]
		k = d + 1
	}
	if k >= len(s) || s[k] != ':' {
		return "", "", 0, false
	}
	k++
	if k < len(s) {
		if !isSpaceRE(s[k]) {
			return "", "", 0, false
		}
		k++
	}
	return s[:j], pid, k, true
}

// trimKernTS removes the kernel ring buffer timestamp
//
//	^\[\s*\d+\.\d+\]\s*
func trimKernTS(s string) string {
	if len(s) == 0 || s[0] != '[' {
		return s
	}
	i := 1
	for i < len(s) && isSpaceRE(s[i]) {
		i++
	}
	d := i
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i == d || i >= len(s) || s[i] != '.' {
		return s
	}
	i++
	d = i
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i == d || i >= len(s) || s[i] != ']' {
		return s
	}
	i++
	for i < len(s) && isSpaceRE(s[i]) {
		i++
	}
	return s[i:]
}

// findFWTag finds the leftmost iptables log prefix
//
//	\[([^\[\]\s]+)\]\s*(?:DESCR=|IN=)
//
// and returns the bounds of the tag (the submatch).
func findFWTag(s string) (start, end int, ok bool) {
	for off := 0; ; {
		i := strings.IndexByte(s[off:], '[')
		if i < 0 {
			return 0, 0, false
		}
		i += off
		j := i + 1
		for j < len(s) && s[j] != '[' && s[j] != ']' && !isSpaceRE(s[j]) {
			j++
		}
		if j > i+1 && j < len(s) && s[j] == ']' {
			k := j + 1
			for k < len(s) && isSpaceRE(s[k]) {
				k++
			}
			if strings.HasPrefix(s[k:], "DESCR=") || strings.HasPrefix(s[k:], "IN=") {
				return i + 1, j, true
			}
		}
		off = i + 1
	}
}

// normalizeSpace is strings.Join(strings.Fields(s), " "), without
// allocating when s is already normalized (the usual case).
func normalizeSpace(s string) string {
	prevSpace := true // a leading space is not normalized
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r' {
			return strings.Join(strings.Fields(s), " ")
		}
		if c == ' ' {
			if prevSpace {
				return strings.Join(strings.Fields(s), " ")
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
	}
	if prevSpace && len(s) > 0 {
		return strings.Join(strings.Fields(s), " ")
	}
	return s
}
