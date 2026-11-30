package client

import (
	"net"
	"testing"
)

func TestIsBlockedIP(t *testing.T) {
	cases := []struct {
		name         string
		ip           string
		allowPrivate bool
		want         bool
	}{
		{name: "loopback", ip: "127.0.0.1", want: true},
		{name: "private 10/8", ip: "10.0.0.1", want: true},
		{name: "private 172.16/12", ip: "172.16.0.1", want: true},
		{name: "private 192.168/16", ip: "192.168.1.1", want: true},
		{name: "link-local metadata", ip: "169.254.169.254", want: true},
		{name: "ipv6 loopback", ip: "::1", want: true},
		{name: "ipv6 private", ip: "fc00::1", want: true},
		{name: "ipv6 link-local", ip: "fe80::1", want: true},
		{name: "multicast", ip: "224.0.0.1", want: true},
		{name: "unspecified ipv4", ip: "0.0.0.0", want: true},
		{name: "public ipv4", ip: "8.8.8.8", want: false},
		{name: "public ipv6", ip: "2606:4700:4700::1111", want: false},
		{name: "loopback allowed for dev", ip: "127.0.0.1", allowPrivate: true, want: false},
		{name: "private allowed for dev", ip: "10.0.0.1", allowPrivate: true, want: false},
		{name: "ipv6 private allowed for dev", ip: "fc00::1", allowPrivate: true, want: false},
		{name: "metadata remains blocked for dev", ip: "169.254.169.254", allowPrivate: true, want: true},
		{name: "multicast remains blocked for dev", ip: "224.0.0.1", allowPrivate: true, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ip := net.ParseIP(tc.ip)
			if ip == nil {
				t.Fatalf("net.ParseIP(%q) = nil", tc.ip)
			}
			if got := isBlockedIP(ip, tc.allowPrivate); got != tc.want {
				t.Errorf("isBlockedIP(%s, %v) = %v, want %v", tc.ip, tc.allowPrivate, got, tc.want)
			}
		})
	}
}
