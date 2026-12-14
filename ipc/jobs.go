package ipc

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	DefaultJobStoreCapacity = 256
	DefaultJobTTL           = 15 * time.Minute
)

var (
	ErrJobNotFound      = errors.New("job not found")
	ErrJobStoreFull     = errors.New("job store is full")
	ErrInvalidJobState  = errors.New("invalid job state transition")
	ErrInvalidJobResult = errors.New("invalid job result")
)

// JobState describes the lifecycle of a job.
type JobState string

const (
	JobQueued    JobState = "queued"
	JobRunning   JobState = "running"
	JobSucceeded JobState = "succeeded"
	JobFailed    JobState = "failed"
	JobCanceled  JobState = "canceled"
)

// Done reports whether the job has ended.
func (s JobState) Done() bool {
	return s == JobSucceeded || s == JobFailed || s == JobCanceled
}

// Job is one call that the runtime runs. Result is set when the job
// succeeds and Error when it fails or a client cancels it.
type Job struct {
	ID         string          `json:"id"`
	Method     string          `json:"method"`
	State      JobState        `json:"state"`
	CreatedAt  time.Time       `json:"created_at"`
	StartedAt  *time.Time      `json:"started_at,omitempty"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      *Error          `json:"error,omitempty"`
}

// JobEvent is the data of a job event. Truncated is true when the result
// did not fit in an event. Read the job with job.get to get the result.
type JobEvent struct {
	Job       Job  `json:"job"`
	Truncated bool `json:"truncated,omitempty"`
}

// Payload encodes the event. A result over the event size limit is left
// out, so the event still names the job and its state.
func (event JobEvent) Payload() ([]byte, error) {
	data, err := json.Marshal(event)
	if err != nil || len(data) <= maxEventPayloadSize {
		return data, err
	}
	event.Truncated = true
	event.Job.Result = nil
	event.Job.Error = nil
	return json.Marshal(event)
}

type storedJob struct {
	sequence uint64
	job      Job
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	keep     bool
}

// JobStoreOption configures a JobStore.
type JobStoreOption func(*jobStoreConfig)

type jobStoreConfig struct {
	capacity int
}

// WithJobStoreCapacity sets the most jobs that the store holds.
func WithJobStoreCapacity(capacity int) JobStoreOption {
	return func(config *jobStoreConfig) {
		if capacity > 0 {
			config.capacity = capacity
		}
	}
}

// JobStore holds the jobs of the calls. A job of an async call stays in the
// store for the TTL after it ends, so a client can read its result later.
// The job of a sync call leaves the store when it ends, because its
// response carries the result. All returned jobs are copies.
type JobStore struct {
	sequence uint64
	mu       sync.Mutex
	jobs     map[string]*storedJob
	capacity int
	ttl      time.Duration
	events   chan JobEvent
}

// NewJobStore returns an empty job store.
func NewJobStore(options ...JobStoreOption) *JobStore {
	config := jobStoreConfig{capacity: DefaultJobStoreCapacity}
	for _, option := range options {
		if option != nil {
			option(&config)
		}
	}
	return &JobStore{
		jobs:     make(map[string]*storedJob),
		capacity: config.capacity,
		ttl:      DefaultJobTTL,
		events:   make(chan JobEvent, config.capacity),
	}
}

// Create adds a queued job for method. The job context ends when parent
// ends or the job ends. With keep, the store keeps the job after it ends
// and sends its terminal event on Events.
func (s *JobStore) Create(parent context.Context, method string, keep bool) (Job, error) {
	if method == "" {
		return Job{}, ErrInvalidJobState
	}
	if parent == nil {
		parent = context.Background()
	}
	id, err := newJobID()
	if err != nil {
		return Job{}, err
	}
	ctx, cancel := context.WithCancel(parent)
	job := Job{ID: id, Method: method, State: JobQueued, CreatedAt: time.Now().UTC()}

	s.mu.Lock()
	s.pruneLocked(time.Now())
	if len(s.jobs) >= s.capacity && !s.evictLocked() {
		s.mu.Unlock()
		cancel()
		return Job{}, ErrJobStoreFull
	}
	s.sequence++
	s.jobs[id] = &storedJob{sequence: s.sequence, job: job, ctx: ctx, cancel: cancel, done: make(chan struct{}), keep: keep}
	s.mu.Unlock()
	return job, nil
}

// discard forgets a call that the dispatcher refused. No client received
// its ID, so it has no terminal event or retained result.
func (s *JobStore) discard(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if stored := s.jobs[id]; stored != nil && stored.job.State == JobQueued {
		delete(s.jobs, id)
		stored.cancel()
		close(stored.done)
	}
}

// Start marks a queued job as running and returns its context. The runtime
// stops the work when the context ends.
func (s *JobStore) Start(id string) (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, ok := s.jobs[id]
	if !ok {
		return nil, ErrJobNotFound
	}
	if stored.job.State != JobQueued {
		return nil, ErrInvalidJobState
	}
	now := time.Now().UTC()
	stored.job.State = JobRunning
	stored.job.StartedAt = &now
	return stored.ctx, nil
}

// Succeed ends a running job with a JSON result. The store keeps a compact
// copy, so the result stays on one line of the NDJSON stream.
func (s *JobStore) Succeed(id string, result json.RawMessage) error {
	var compact bytes.Buffer
	if len(result) > 0 {
		if err := json.Compact(&compact, result); err != nil {
			return ErrInvalidJobResult
		}
	}
	return s.finish(id, JobSucceeded, compact.Bytes(), nil)
}

// Fail ends a running job with an error.
func (s *JobStore) Fail(id string, failure *Error) error {
	if failure == nil || failure.Code == "" || failure.Message == "" ||
		(len(failure.Data) != 0 && !json.Valid(failure.Data)) {
		return ErrInvalidJobResult
	}
	return s.finish(id, JobFailed, nil, failure.clone())
}

// Cancel ends a queued or running job and ends its context.
func (s *JobStore) Cancel(id string) error {
	return s.finish(id, JobCanceled, nil, errCallCanceled())
}

// errCallCanceled is the error of a call that a client canceled.
func errCallCanceled() *Error {
	return Errorf(CodeCanceled, "the call was canceled")
}

// CancelAll cancels every job that has not ended.
func (s *JobStore) CancelAll() {
	s.cancelAll(errCallCanceled())
}

func (s *JobStore) cancelAll(reason *Error) {
	s.mu.Lock()
	ids := make([]string, 0, len(s.jobs))
	for id, stored := range s.jobs {
		if !stored.job.State.Done() {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	for _, id := range ids {
		_ = s.finish(id, JobCanceled, nil, reason)
	}
}

// Get returns a copy of a job.
func (s *JobStore) Get(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(time.Now())
	stored, ok := s.jobs[id]
	if !ok {
		return Job{}, false
	}
	return cloneJob(stored.job), true
}

// List returns copies of all jobs, the newest first.
func (s *JobStore) List() []Job {
	return s.list(true)
}

// summaries keeps job.list within one frame even for large results.
func (s *JobStore) summaries() []Job {
	return s.list(false)
}

func (s *JobStore) list(details bool) []Job {
	s.mu.Lock()
	s.pruneLocked(time.Now())
	jobs := make([]Job, 0, len(s.jobs))
	for _, stored := range s.jobs {
		job := stored.job
		if !details {
			job.Result, job.Error = nil, nil
		}
		jobs = append(jobs, cloneJob(job))
	}
	// A coarse system clock can give consecutive jobs the same timestamp.
	slices.SortFunc(jobs, func(a, b Job) int { return cmp.Compare(s.jobs[b.ID].sequence, s.jobs[a.ID].sequence) })
	s.mu.Unlock()
	return jobs
}

// Context returns the context of a job that the store holds.
func (s *JobStore) Context(id string) (context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, ok := s.jobs[id]
	if !ok {
		return nil, false
	}
	return stored.ctx, true
}

// Watch returns a function that waits until the job ends or ctx ends and
// then returns a copy of the job. The job has not ended when ctx ended
// first. Call Watch before the job can end, because the store drops a job
// that it does not keep when the job ends.
func (s *JobStore) Watch(id string) (func(ctx context.Context) Job, error) {
	s.mu.Lock()
	s.pruneLocked(time.Now())
	stored, ok := s.jobs[id]
	s.mu.Unlock()
	if !ok {
		return nil, ErrJobNotFound
	}
	return func(ctx context.Context) Job {
		select {
		case <-stored.done:
		case <-ctx.Done():
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return cloneJob(stored.job)
	}, nil
}

// Events returns the terminal events of the jobs that the store keeps. The
// channel has a bound. When a reader falls behind, the store drops new
// events and does not block the runtime.
func (s *JobStore) Events() <-chan JobEvent {
	return s.events
}

func (s *JobStore) finish(id string, state JobState, result json.RawMessage, failure *Error) error {
	s.mu.Lock()
	stored, ok := s.jobs[id]
	if !ok {
		s.mu.Unlock()
		return ErrJobNotFound
	}
	switch {
	case stored.job.State.Done():
		s.mu.Unlock()
		return ErrInvalidJobState
	case state != JobCanceled && stored.job.State != JobRunning:
		s.mu.Unlock()
		return ErrInvalidJobState
	}
	now := time.Now().UTC()
	stored.job.State = state
	stored.job.FinishedAt = &now
	stored.job.Result = result
	stored.job.Error = failure
	stored.cancel()
	close(stored.done)
	if !stored.keep {
		delete(s.jobs, id)
		s.mu.Unlock()
		return nil
	}
	event := JobEvent{Job: cloneJob(stored.job)}
	s.mu.Unlock()
	select {
	case s.events <- event:
	default:
	}
	return nil
}

func (s *JobStore) pruneLocked(now time.Time) {
	for id, stored := range s.jobs {
		if stored.job.FinishedAt != nil && now.Sub(*stored.job.FinishedAt) >= s.ttl {
			delete(s.jobs, id)
		}
	}
}

// evictLocked removes the job that ended first, to make room for a new one.
func (s *JobStore) evictLocked() bool {
	var oldestID string
	var oldest time.Time
	for id, stored := range s.jobs {
		if stored.job.FinishedAt == nil {
			continue
		}
		if oldestID == "" || stored.job.FinishedAt.Before(oldest) {
			oldestID, oldest = id, *stored.job.FinishedAt
		}
	}
	if oldestID == "" {
		return false
	}
	delete(s.jobs, oldestID)
	return true
}

func cloneJob(job Job) Job {
	job.Result = cloneRaw(job.Result)
	job.Error = job.Error.clone()
	if job.StartedAt != nil {
		started := *job.StartedAt
		job.StartedAt = &started
	}
	if job.FinishedAt != nil {
		finished := *job.FinishedAt
		job.FinishedAt = &finished
	}
	return job
}

func newJobID() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(data[:]), nil
}
