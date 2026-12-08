package domain

// JobStatus is the lifecycle state of a job.
type JobStatus string

const (
	StatusQueued      JobStatus = "queued"
	StatusDownloading JobStatus = "downloading"
	StatusProbing     JobStatus = "probing"
	StatusProcessing  JobStatus = "processing"
	StatusUploading   JobStatus = "uploading"
	StatusCompleted   JobStatus = "completed"
	StatusFailed      JobStatus = "failed"
	StatusCanceled    JobStatus = "canceled"
)

// IsTerminal reports whether a status can no longer transition.
func (s JobStatus) IsTerminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusCanceled
}

// Job is the repository/API view of a queued processing request. Paths are
// always relative to configured roots and are never returned to clients.
type Job struct {
	ID           string
	APIKeyID     int64
	Profile      string
	Operation    string
	Config       string // JSON
	Bucket       string
	InputPrefix  string
	InputKey     string
	InputPath    string // relative to upload root (for backward compat)
	OutputPrefix string
	// OutputRelPrefix is the effective per-job output prefix relative to the
	// configured output/streams root (e.g. the Musix song uuid for audio.hls
	// re-processing). Empty means "use the job ID".
	OutputRelPrefix string
	OutputPath      string // relative to output root (for backward compat)
	OutputName      string
	OutputMIME      string
	OutputSHA256    string
	OutputSize      int64
	CallbackURL     string
	CallbackID      string // optional identifier resolved through allowlist
	Status          JobStatus
	Progress        int
	OptionsJSON     string

	InputSize       int64
	InputSHA256     string
	InputDurationMS int64

	ProbeDuration     float64
	ProbeCodec        string
	ProbeWidth        int
	ProbeHeight       int
	ProbeBitRate      int64
	ProbeAudioStreams int
	ProbeSampleRate   int
	ProbeChannels     int
	LoudnessLUFS      *float64

	Outputs      []Output
	ErrorCode    string
	ErrorMessage string
	ExitCode     int

	Attempts        int
	CancelRequested bool
	WorkerID        string

	CreatedAt   string
	StartedAt   string
	HeartbeatAt string
	FinishedAt  string
	ExpiresAt   string
}

// EffectiveOutputPrefix returns the per-job output prefix: the explicit
// output_rel_prefix when set, otherwise the job ID.
func (j *Job) EffectiveOutputPrefix() string {
	if j == nil {
		return ""
	}
	if j.OutputRelPrefix != "" {
		return j.OutputRelPrefix
	}
	return j.ID
}

// Output is a single output entry recorded on a completed job.
type Output struct {
	Key            string `json:"key"`
	SizeBytes      int64  `json:"size_bytes"`
	ContentType    string `json:"content_type"`
	ChecksumSHA256 string `json:"checksum_sha256"`
}

// Output is the public output metadata embedded in a status response.
type PublicOutput struct {
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes"`
	MIME        string `json:"mime"`
	SHA256      string `json:"sha256"`
	DownloadURL string `json:"download_url"`
}

// Error is the public, safe error object embedded in a status response.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// StatusMachine validates that a transition from `from` to `to` is allowed.
func (s JobStatus) StatusMachine(from, to JobStatus) bool {
	// Define valid transitions
	valid := map[JobStatus][]JobStatus{
		StatusQueued:      {StatusDownloading, StatusCanceled},
		StatusDownloading: {StatusProbing, StatusFailed, StatusCanceled},
		StatusProbing:     {StatusProcessing, StatusFailed, StatusCanceled},
		StatusProcessing:  {StatusUploading, StatusFailed, StatusCanceled, StatusQueued},
		StatusUploading:   {StatusCompleted, StatusFailed, StatusCanceled},
		StatusCompleted:   {}, // terminal
		StatusFailed:      {}, // terminal
		StatusCanceled:    {}, // terminal
	}
	for _, v := range valid[s] {
		if v == to {
			return true
		}
	}
	return false
}
