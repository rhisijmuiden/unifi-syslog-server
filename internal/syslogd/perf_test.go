// SPDX-License-Identifier: AGPL-3.0-or-later

package syslogd

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
)

func TestIPCache(t *testing.T) {
	var c ipCache
	for _, a := range []*net.UDPAddr{
		{IP: net.ParseIP("192.168.1.1")}, {IP: net.ParseIP("192.168.1.1").To4()}, {IP: net.ParseIP("::1")},
		{IP: net.ParseIP("fe80::1"), Zone: "eth0"}, {IP: net.ParseIP("::ffff:10.0.0.1")}, {IP: nil},
	} {
		for range 2 {
			if got, want := c.lookup(a), addrIP(a); got != want {
				t.Fatalf("lookup(%v) = %q, want %q", a, got, want)
			}
		}
	}
	for i := range maxCachedIPs + 10 {
		a := &net.UDPAddr{IP: net.IPv4(10, byte(i>>16), byte(i>>8), byte(i))}
		if got, want := c.lookup(a), addrIP(a); got != want {
			t.Fatalf("lookup(%v) = %q, want %q", a, got, want)
		}
	}
	if len(c.m) > maxCachedIPs {
		t.Fatalf("cache grew to %d", len(c.m))
	}
}

// BenchmarkSenderIP is the per-datagram cost of naming the sender.
func BenchmarkSenderIP(b *testing.B) {
	addrs := []net.Addr{&net.UDPAddr{IP: net.ParseIP("192.168.1.1")}, &net.UDPAddr{IP: net.ParseIP("192.168.1.2")}, &net.UDPAddr{IP: net.ParseIP("10.20.0.1")}}
	b.Run("addrIP", func(b *testing.B) {
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			addrIP(addrs[i%len(addrs)])
			i++
		}
	})
	b.Run("ipCache", func(b *testing.B) {
		var c ipCache
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			c.lookup(addrs[i%len(addrs)])
			i++
		}
	})
}

func TestReadFrameBounded(t *testing.T) {
	big := strings.Repeat("x", 3*maxMsg)
	in := "10 <13>hello\n" + "<13>plain line\n" + "99999999 x\n" + big + "\n" + "<13>after\n" + "5 <13>a" + "123" + big + " tail\n" + "<13>last"
	r := bufio.NewReaderSize(strings.NewReader(in), 64*1024)
	want := []string{"<13>hello\n", "<13>plain line\n", "99999999 x\n", big[:maxMsg], "<13>after\n", "<13>a", ("123" + big)[:maxMsg], "<13>last"}
	for i, w := range want {
		got, err := readFrame(r)
		if string(got) != w {
			t.Fatalf("frame %d: got %d bytes %.40q, want %d bytes %.40q (err %v)", i, len(got), got, len(w), w, err)
		}
	}
	if _, err := readFrame(r); err != io.EOF {
		t.Fatalf("want EOF, got %v", err)
	}
}
