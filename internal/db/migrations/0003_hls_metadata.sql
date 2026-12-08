-- Musix HLS integration: loudness result, probe audio details, and the
-- effective output prefix (song uuid for re-processable HLS jobs).
ALTER TABLE jobs ADD COLUMN loudness_lufs REAL;
ALTER TABLE jobs ADD COLUMN probe_sample_rate INTEGER;
ALTER TABLE jobs ADD COLUMN probe_channels INTEGER;
ALTER TABLE jobs ADD COLUMN output_rel_prefix TEXT NOT NULL DEFAULT '';
