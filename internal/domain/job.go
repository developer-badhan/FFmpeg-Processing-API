package domain

// JobStatus is the lifecycle state of a job.
type JobStatus string

const (
	StatusQueued     JobStatus = "queued"
	StatusProcessing JobStatus = "processing"
	StatusCompleted  JobStatus = "completed"
	StatusFailed     JobStatus = "failed"
	StatusCanceled   JobStatus = "canceled"
)

// IsTerminal reports whether a status can no longer transition.
func (s JobStatus) IsTerminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusCanceled
}

// Job is the repository/API view of a queued processing request. Paths are
// always relative to configured roots and are never returned to clients.
type Job struct {
	ID          string
	APIKeyID    int64
	Profile     string
	Status      JobStatus
	Progress    int
	OptionsJSON string

	InputPath       string
	InputSize       int64
	InputSHA256     string
	InputDurationMS int64

	OutputPath   string
	OutputSize   int64
	OutputMIME   string
	OutputSHA256 string
	OutputName   string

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

// Output is the public output metadata embedded in a status response.
type Output struct {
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
