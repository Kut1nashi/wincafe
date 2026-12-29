package cli

import (
	"bytes"
	"testing"
	"time"

	"github.com/Kut1nashi/wincafe/internal/power"
)

func TestParseDurationFlex(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
	}{
		{"0", 0},
		{"3600", 3600 * time.Second},
		{"45s", 45 * time.Second},
		{"2h30m", 2*time.Hour + 30*time.Minute},
		{" 120 ", 2 * time.Minute},
	}
	for _, tc := range tests {
		got, err := ParseDurationFlex(tc.in)
		if err != nil {
			t.Fatalf("ParseDurationFlex(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseDurationFlex(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	if _, err := ParseDurationFlex("nope"); err == nil {
		t.Fatalf("expected error for invalid duration")
	}
}

func TestParseUntil(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 29, 22, 0, 0, 0, loc)

	// Later today.
	got, err := ParseUntil("23:30", now)
	if err != nil {
		t.Fatalf("ParseUntil(23:30): %v", err)
	}
	want := time.Date(2026, 12, 29, 23, 30, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// Already passed today -> rolls over to tomorrow.
	got, err = ParseUntil("08:15", now)
	if err != nil {
		t.Fatalf("ParseUntil(08:15): %v", err)
	}
	want = time.Date(2026, 12, 30, 8, 15, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// Full local date-time.
	got, err = ParseUntil("2026-12-31 09:00", now)
	if err != nil {
		t.Fatalf("ParseUntil(full): %v", err)
	}
	want = time.Date(2026, 12, 31, 9, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// RFC3339.
	got, err = ParseUntil("2026-12-30T10:00:00Z", now)
	if err != nil {
		t.Fatalf("ParseUntil(RFC3339): %v", err)
	}
	if got.UTC().Hour() != 10 || got.UTC().Day() != 30 {
		t.Fatalf("unexpected RFC3339 parse: %v", got)
	}
}

func TestParseArgsCaffeinateStyle(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	var stderr bytes.Buffer

	parsed, err := ParseArgs([]string{"-disq", "-t", "2m30s", "--", "cmd.exe", "/C", "echo", "hi"}, now, &stderr)
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}
	if parsed.Cmd != CmdRun {
		t.Fatalf("Cmd = %v, want CmdRun", parsed.Cmd)
	}
	if !parsed.Run.Display || !parsed.Run.Idle || !parsed.Run.ACSystem || !parsed.Run.Quiet {
		t.Fatalf("expected -d -i -s -q to be true, got %+v", parsed.Run)
	}
	if !parsed.Run.EffectiveACOnly() {
		t.Fatalf("expected -s to enable AC-only")
	}
	if parsed.Run.Duration != 150*time.Second {
		t.Fatalf("Duration = %v, want 2m30s", parsed.Run.Duration)
	}
	wantFlags := power.ESDisplayRequired | power.ESSystemRequired
	if got := parsed.Run.EffectiveFlags(); got != wantFlags {
		t.Fatalf("EffectiveFlags = 0x%08x, want 0x%08x", uint32(got), uint32(wantFlags))
	}
	if len(parsed.Run.Command) != 4 || parsed.Run.Command[0] != "cmd.exe" {
		t.Fatalf("unexpected Command: %v", parsed.Run.Command)
	}
}

func TestParseArgsErrors(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	cases := [][]string{
		{"-t", "10", "--until", "12:00"},
		{"-t", "0"},
		{"-t", "-5s"},
		{"--min-battery", "101"},
		{"--min-battery", "-1"},
		{"status", "extra"},
	}
	for _, args := range cases {
		var stderr bytes.Buffer
		if _, err := ParseArgs(args, now, &stderr); err == nil {
			t.Fatalf("expected error for args %v", args)
		}
	}
}
