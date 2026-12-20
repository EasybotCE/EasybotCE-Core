package rendering

import (
	"context"
	"errors"
	"io"
	"time"
)

var (
	ErrInvalidContext = errors.New("rendering context requires server identity")
	ErrUnavailable    = errors.New("chromium runtime unavailable")
	ErrCircuitOpen    = errors.New("renderer circuit breaker is open")
)

type RenderRequest struct {
	TemplateRoot  string
	ItemPath      string
	Width, Height int
	FullPage      bool
	Wait          time.Duration
	Timeout       time.Duration
	AllowNoServer bool
	Context       RenderContext
	ServerID      string
	TemplateID    string
	ItemKey       string
}
type RenderResult struct {
	JobID          string        `json:"renderId"`
	PNG            []byte        `json:"-"`
	Width          int           `json:"width"`
	Height         int           `json:"height"`
	Duration       time.Duration `json:"duration"`
	Logs           []string      `json:"logs,omitempty"`
	FailedRequests []string      `json:"failedRequests,omitempty"`
}
type RenderJob struct {
	ID             string        `json:"id"`
	ServerID       string        `json:"serverId,omitempty"`
	TemplateID     string        `json:"templateId"`
	ItemKey        string        `json:"itemKey"`
	Status         string        `json:"status"`
	StartedAt      time.Time     `json:"startedAt"`
	FinishedAt     time.Time     `json:"finishedAt"`
	Duration       time.Duration `json:"duration"`
	Error          string        `json:"error,omitempty"`
	Width          int           `json:"width"`
	Height         int           `json:"height"`
	Logs           []string      `json:"logs,omitempty"`
	FailedRequests []string      `json:"failedRequests,omitempty"`
	ExpiresAt      time.Time     `json:"expiresAt"`
}
type Renderer interface {
	Render(context.Context, RenderRequest) (RenderResult, error)
}
type JobStore interface {
	GetJob(context.Context, string) (RenderJob, error)
	OpenJobImage(context.Context, string) (io.ReadCloser, error)
}
type RuntimeStatus struct {
	Available  bool      `json:"available"`
	Executable string    `json:"executable,omitempty"`
	Source     string    `json:"source,omitempty"`
	Version    string    `json:"version,omitempty"`
	CheckedAt  time.Time `json:"checkedAt"`
	Error      string    `json:"error,omitempty"`
}
type Runtime interface {
	Probe(context.Context) RuntimeStatus
}
type PreviewService struct{ renderer Renderer }

func NewPreviewService(r Renderer) *PreviewService { return &PreviewService{renderer: r} }
func (s *PreviewService) Preview(ctx context.Context, req RenderRequest) (RenderResult, error) {
	return s.renderer.Render(ctx, req)
}
