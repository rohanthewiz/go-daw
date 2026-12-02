package web

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rohanthewiz/go-daw/config"
)

// TestBindsLoopbackOnly (N-039): only an explicit loopback bind turns on the
// Host check and the "this computer only" log. Anything that other
// machines can reach, or that doesn't parse, counts as LAN mode.
func TestBindsLoopbackOnly(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8000": true,
		"localhost:8000": true,
		"[::1]:8000":     true,
		"127.0.0.2:8000": true, // all of 127/8 is loopback
		":8000":          false,
		"0.0.0.0:8000":   false,
		"[::]:8000":      false,
		"192.168.1.5:80": false,
		"127.0.0.1":      false, // no port: unparseable, so the cautious path
	}
	for addr, want := range cases {
		if got := bindsLoopbackOnly(addr); got != want {
			t.Errorf("bindsLoopbackOnly(%q) = %v, want %v", addr, got, want)
		}
	}
}

// TestIsLoopbackHost: the names a browser on this machine sends are
// accepted; a rebinding attacker's own hostname (what DNS rebinding leaves in
// the Host header) and a LAN address are not.
func TestIsLoopbackHost(t *testing.T) {
	cases := map[string]bool{
		"localhost:8000":         true,
		"LOCALHOST:8000":         true,
		"localhost":              true,
		"127.0.0.1:8000":         true,
		"[::1]:8000":             true,
		"[::1]":                  true,
		"evil.example:8000":      false,
		"localhost.evil.example": false,
		"192.168.1.5:8000":       false,
		"":                       false,
	}
	for host, want := range cases {
		if got := isLoopbackHost(host); got != want {
			t.Errorf("isLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

// TestListWavFiles: the WAV list covers exactly the two folders the mixer
// allows, samples first, .wav only (any case), top level only, and a
// missing folder is simply empty.
func TestListWavFiles(t *testing.T) {
	root := t.TempDir()
	samples := filepath.Join(root, "samples")
	recordings := filepath.Join(root, "recordings")
	for _, d := range []string{samples, filepath.Join(samples, "sub"), recordings} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		filepath.Join(samples, "kick.wav"),
		filepath.Join(samples, "SNARE.WAV"),
		filepath.Join(samples, "notes.txt"),
		filepath.Join(samples, "sub", "deep.wav"), // nested: not listed
		filepath.Join(recordings, "bounce-1.wav"),
	} {
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := &Server{cfg: &config.Config{SamplesDir: samples, RecordingsDir: recordings}}
	want := []string{
		filepath.Join(samples, "SNARE.WAV"),
		filepath.Join(samples, "kick.wav"),
		filepath.Join(recordings, "bounce-1.wav"),
	}
	if got := srv.listWavFiles(); !slices.Equal(got, want) {
		t.Fatalf("listWavFiles = %q, want %q", got, want)
	}

	srv.cfg.SamplesDir = filepath.Join(root, "missing")
	if got := srv.listWavFiles(); !slices.Equal(got, want[2:]) {
		t.Fatalf("with samples missing: %q, want only the recording", got)
	}
}
