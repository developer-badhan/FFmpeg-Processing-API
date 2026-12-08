package media

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestComputePeaks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "raw.f32le")
	// 1000 samples: first half quiet (0.25), second half loud (0.9, clamped).
	buf := make([]byte, 1000*4)
	for i := 0; i < 1000; i++ {
		v := float32(0.25)
		if i >= 500 {
			v = float32(-0.9)
		}
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	peaks, err := ComputePeaks(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(peaks) != 100 {
		t.Fatalf("peaks len = %d, want 100", len(peaks))
	}
	if peaks[0] != 0.25 || peaks[49] != 0.25 {
		t.Fatalf("quiet peaks = %v/%v, want 0.25", peaks[0], peaks[49])
	}
	if peaks[50] != 0.9 || peaks[99] != 0.9 {
		t.Fatalf("loud peaks = %v/%v, want 0.9", peaks[50], peaks[99])
	}
}

func TestParseLoudnessLUFS(t *testing.T) {
	out := "foo\n[Parsed_ebur128_0 @ 0x1] \n    I:         -14.2 LUFS\n    Threshold: -24.0 LUFS\n"
	got := ParseLoudnessLUFS(out)
	if got == nil || *got != -14.2 {
		t.Fatalf("loudness = %v, want -14.2", got)
	}
	if got := ParseLoudnessLUFS("no summary here"); got != nil {
		t.Fatalf("loudness = %v, want nil", got)
	}
}
