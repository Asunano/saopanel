package main

import "testing"

func TestPublicListen(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:8080", false},
		{"127.0.0.2:8080", false},
		{"[::1]:8080", false},
		{"localhost:8080", false},
		{"LOCALHOST:8080", false},
		{":8080", true},
		{"0.0.0.0:8080", true},
		{"[::]:8080", true},
		{"203.0.113.10:8080", true},
		{"panel.example.com:8080", true},
		{"not-a-listen-address", true},
	}
	for _, tt := range tests {
		if got := publicListen(tt.addr); got != tt.want {
			t.Fatalf("publicListen(%q) = %v, want %v", tt.addr, got, tt.want)
		}
	}
}
