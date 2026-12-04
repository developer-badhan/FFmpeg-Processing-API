// Package api wires the HTTP router, middleware and handlers together.
package api

import (
	"database/sql"
	"log/slog"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/auth"
	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/jobs"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

// App holds the shared dependencies of all handlers. It is constructed once at
// startup and grows as features are added in later build stages.
type App struct {
	Config    *config.Config
	Logger    *slog.Logger
	StartedAt time.Time

	DB        *sql.DB
	Keys      *auth.Store
	Limiter   *auth.Limiter
	Storage   *storage.Storage
	Store     storage.ObjectStore
	Jobs      *db.Jobs
	Manager   *jobs.Manager
	UploadSem chan struct{}
}
