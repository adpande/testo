package scheduler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Job struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Schedule   string   `json:"schedule"`
	Enabled    bool     `json:"enabled"`
	Group      string   `json:"group,omitempty"`
	IDs        []string `json:"ids,omitempty"`
	CreatedAt  string   `json:"created_at"`
	LastRunAt  string   `json:"last_run_at,omitempty"`
	LastStatus string   `json:"last_status,omitempty"`
	NextRunAt  string   `json:"next_run_at,omitempty"`
}

type Store struct {
	path string
	mu   sync.Mutex
	jobs []Job
}

func NewStore(path string) (*Store, error) {
	s := &Store{path: path}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.jobs = []Job{}
			return nil
		}
		return fmt.Errorf("read schedules %q: %w", s.path, err)
	}
	var jobs []Job
	if err := json.Unmarshal(data, &jobs); err != nil {
		return fmt.Errorf("parse schedules %q: %w", s.path, err)
	}
	s.jobs = jobs
	return nil
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create schedules dir: %w", err)
	}
	data, err := json.MarshalIndent(s.jobs, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal schedules: %w", err)
	}
	return os.WriteFile(s.path, data, 0o644)
}

func (s *Store) List() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Job, len(s.jobs))
	copy(out, s.jobs)
	return out
}

func (s *Store) Get(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.ID == id {
			return j, true
		}
	}
	return Job{}, false
}

func (s *Store) Add(name, expr, group string, ids []string) (Job, error) {
	parsed, err := ParseSchedule(expr)
	if err != nil {
		return Job{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Scheduled Run"
	}

	cleanedIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		if t := strings.TrimSpace(id); t != "" {
			cleanedIDs = append(cleanedIDs, t)
		}
	}

	now := time.Now()
	job := Job{
		ID:        newJobID(),
		Name:      name,
		Schedule:  parsed.Expr,
		Enabled:   true,
		Group:     strings.TrimSpace(group),
		IDs:       cleanedIDs,
		CreatedAt: now.Format(time.RFC3339),
		NextRunAt: parsed.Next(now).Format(time.RFC3339),
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs = append(s.jobs, job)
	if err := s.saveLocked(); err != nil {
		return Job{}, err
	}
	return job, nil
}

func (s *Store) Toggle(id string, enabled bool) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID != id {
			continue
		}
		s.jobs[i].Enabled = enabled
		if enabled {
			if parsed, err := ParseSchedule(s.jobs[i].Schedule); err == nil {
				s.jobs[i].NextRunAt = parsed.Next(time.Now()).Format(time.RFC3339)
			}
		} else {
			s.jobs[i].NextRunAt = ""
		}
		if err := s.saveLocked(); err != nil {
			return Job{}, err
		}
		return s.jobs[i], nil
	}
	return Job{}, os.ErrNotExist
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			s.jobs = append(s.jobs[:i], s.jobs[i+1:]...)
			return s.saveLocked()
		}
	}
	return os.ErrNotExist
}

// DueJobs finds enabled jobs due at now, advances their NextRunAt immediately
// to prevent double firing, persists the store, and returns the jobs to trigger.
func (s *Store) DueJobs(now time.Time) []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []Job
	changed := false

	for i := range s.jobs {
		j := &s.jobs[i]
		if !j.Enabled {
			continue
		}
		parsed, err := ParseSchedule(j.Schedule)
		if err != nil {
			continue
		}
		var next time.Time
		if j.NextRunAt != "" {
			if t, parseErr := time.Parse(time.RFC3339, j.NextRunAt); parseErr == nil {
				next = t
			}
		}
		if next.IsZero() {
			j.NextRunAt = parsed.Next(now).Format(time.RFC3339)
			changed = true
			continue
		}
		if !now.Before(next) {
			due = append(due, *j)
			j.LastRunAt = now.Format(time.RFC3339)
			j.LastStatus = "triggered"
			j.NextRunAt = parsed.Next(now).Format(time.RFC3339)
			changed = true
		}
	}
	if changed {
		_ = s.saveLocked()
	}
	return due
}

func (s *Store) MarkStatus(id, status string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			s.jobs[i].LastRunAt = at.Format(time.RFC3339)
			s.jobs[i].LastStatus = status
			_ = s.saveLocked()
			return
		}
	}
}

func Start(ctx context.Context, store *Store, onFire func(Job) string) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			for _, job := range store.DueJobs(now) {
				status := onFire(job)
				store.MarkStatus(job.ID, status, now)
			}
		}
	}
}

func newJobID() string {
	buf := make([]byte, 6)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
