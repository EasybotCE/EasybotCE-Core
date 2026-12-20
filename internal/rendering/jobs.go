package rendering

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// MemoryJobStore keeps a bounded number of recent render jobs. PNG payloads are
// held in memory by default so an unavailable temp directory cannot break
// rendering; when a directory is configured each payload is written once and
// served through a controlled reader with a fixed TTL.
type MemoryJobStore struct {
	mu      sync.Mutex
	dir     string
	ttl     time.Duration
	limit   int
	maxSize int64
	jobs    map[string]*storedJob
	order   []string
	now     func() time.Time
}

type storedJob struct {
	job    RenderJob
	png    []byte
	path   string
	expiry time.Time
}

func NewJobStore(dir string, ttl time.Duration, limit int) *MemoryJobStore {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if limit <= 0 {
		limit = 32
	}
	if dir != "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			dir = ""
		}
	}
	return &MemoryJobStore{dir: dir, ttl: ttl, limit: limit, maxSize: 32 << 20, jobs: map[string]*storedJob{}, now: time.Now}
}

func newRenderID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "render-" + hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(raw[:])
}

func (s *MemoryJobStore) purgeLocked() {
	now := s.now()
	kept := s.order[:0]
	for _, id := range s.order {
		entry, ok := s.jobs[id]
		if !ok {
			continue
		}
		if now.After(entry.expiry) {
			if entry.path != "" {
				_ = os.Remove(entry.path)
			}
			delete(s.jobs, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
}

func (s *MemoryJobStore) Save(job RenderJob, png []byte) RenderJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked()
	for len(s.jobs) >= s.limit && len(s.order) > 0 {
		oldest := s.order[0]
		s.order = s.order[1:]
		if entry, ok := s.jobs[oldest]; ok {
			if entry.path != "" {
				_ = os.Remove(entry.path)
			}
			delete(s.jobs, oldest)
		}
	}
	if job.ID == "" {
		job.ID = newRenderID()
	}
	job.ExpiresAt = s.now().Add(s.ttl)
	entry := &storedJob{job: job, expiry: job.ExpiresAt}
	if len(png) > 0 {
		if int64(len(png)) > s.maxSize {
			job.Status = "failed"
			job.Error = "render output exceeds the artifact size limit"
		} else if s.dir != "" {
			path := filepath.Join(s.dir, job.ID+".png")
			if err := os.WriteFile(path, png, 0600); err == nil {
				entry.path = path
			} else {
				entry.png = png
			}
		} else {
			entry.png = png
		}
	}
	s.jobs[job.ID] = entry
	s.order = append(s.order, job.ID)
	return job
}

func (s *MemoryJobStore) GetJob(_ context.Context, id string) (RenderJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked()
	entry, ok := s.jobs[id]
	if !ok {
		return RenderJob{}, os.ErrNotExist
	}
	return entry.job, nil
}

func (s *MemoryJobStore) OpenJobImage(_ context.Context, id string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked()
	entry, ok := s.jobs[id]
	if !ok {
		return nil, os.ErrNotExist
	}
	if entry.path != "" {
		return os.Open(entry.path)
	}
	if len(entry.png) == 0 {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytesReader(entry.png)), nil
}

func bytesReader(data []byte) io.Reader { return &sliceReader{data: data} }

type sliceReader struct {
	data []byte
	pos  int
}

func (r *sliceReader) Read(buf []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(buf, r.data[r.pos:])
	r.pos += n
	return n, nil
}

func (s *MemoryJobStore) Purge() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked()
}

var errNoImage = errors.New("render job has no image")
