package media

import (
	"encoding/binary"
	"math"
	"os"
)

// ComputePeaks reads a raw little-endian float32 mono sample stream (as
// produced by `ffmpeg -ac 1 -ar 800 -f f32le`) and returns `samples`
// normalised peak amplitudes in [0, 1], mirroring Musix's waveform
// generation. A short or empty stream yields trailing zero peaks.
func ComputePeaks(path string, samples int) ([]float64, error) {
	if samples <= 0 {
		samples = 100
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	totalFloats := int(info.Size() / 4)
	if totalFloats == 0 {
		return make([]float64, samples), nil
	}
	chunkFloats := totalFloats / samples
	if chunkFloats < 1 {
		chunkFloats = 1
	}

	peaks := make([]float64, 0, samples)
	buf := make([]byte, chunkFloats*4)
	for i := 0; i < samples; i++ {
		startFloat := i * chunkFloats
		if startFloat >= totalFloats {
			peaks = append(peaks, 0)
			continue
		}
		endFloat := startFloat + chunkFloats
		if endFloat > totalFloats {
			endFloat = totalFloats
		}
		n := (endFloat - startFloat) * 4
		if _, err := f.ReadAt(buf[:n], int64(startFloat*4)); err != nil && n == 0 {
			return nil, err
		}
		max := 0.0
		for j := 0; j+4 <= n; j += 4 {
			bits := binary.LittleEndian.Uint32(buf[j : j+4])
			v := math.Abs(float64(math.Float32frombits(bits)))
			if v > max {
				max = v
			}
		}
		if max > 1 {
			max = 1
		}
		peaks = append(peaks, math.Round(max*1000)/1000)
	}
	return peaks, nil
}
