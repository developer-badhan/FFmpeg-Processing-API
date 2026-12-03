package jobs

import "testing"

func TestParseProgressLine(t *testing.T) {
	cases := []struct {
		line string
		us   int64
		end  bool
		ok   bool
	}{
		{"out_time_us=4500000", 4500000, false, true},
		{"out_time_ms=4500000", 4500000, false, true},
		{"out_time_ms=N/A", 0, false, false},
		{"progress=end", 0, true, true},
		{"progress=continue", 0, false, true},
		{"frame=123", 0, false, false},
		{"", 0, false, false},
	}
	for _, tc := range cases {
		us, end, ok := ParseProgressLine(tc.line)
		if us != tc.us || end != tc.end || ok != tc.ok {
			t.Errorf("ParseProgressLine(%q) = (%d,%v,%v), want (%d,%v,%v)",
				tc.line, us, end, ok, tc.us, tc.end, tc.ok)
		}
	}
}

func TestPercentClamps(t *testing.T) {
	if got := Percent(4500000, 10); got != 45 {
		t.Fatalf("want 45, got %d", got)
	}
	if got := Percent(20000000, 10); got != 99 {
		t.Fatalf("want clamped 99, got %d", got)
	}
	if got := Percent(0, 10); got != 0 {
		t.Fatalf("want 0, got %d", got)
	}
	if got := Percent(1000000, 0); got != 0 {
		t.Fatalf("zero duration must give 0, got %d", got)
	}
}
