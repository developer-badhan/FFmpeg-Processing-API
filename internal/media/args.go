package media

// SafePrefix is the mandatory argv prefix for every FFmpeg invocation. It
// disables interactive input, banner noise, overwrite prompts and all network
// protocols before the input path is supplied.
func SafePrefix(input string) []string {
	return []string{
		"-nostdin", "-hide_banner", "-y",
		"-protocol_whitelist", "file",
		"-i", input,
	}
}

// ProgressFlags asks FFmpeg to emit machine-readable progress on stdout.
func ProgressFlags() []string {
	return []string{"-progress", "pipe:1", "-nostats"}
}

// StripMetadataAndQueue prevents source metadata leaking into outputs and
// avoids muxing queue overflows on streams with many packets.
func StripMetadataAndQueue() []string {
	return []string{"-map_metadata", "-1", "-max_muxing_queue_size", "1024"}
}
