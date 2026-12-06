package main

import "testing"

func TestListenPort(t *testing.T) {
	cases := map[string]int{
		"0.0.0.0:56000": 56000,
		"[::]:56000":    56000,
		"127.0.0.1:443": 443,
		"":              0,
		"nonsense":      0,
		"host:port":     0,
	}
	for addr, want := range cases {
		if got := listenPort(addr); got != want {
			t.Errorf("listenPort(%q) = %d, want %d", addr, got, want)
		}
	}
}
