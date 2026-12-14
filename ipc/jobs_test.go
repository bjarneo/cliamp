package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestJobStoreForgetsAJobItDoesNotKeep(t *testing.T) {
	store := NewJobStore()
	job, err := store.Create(context.Background(), "player.next", false)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != JobQueued {
		t.Fatalf("state = %s, want queued", job.State)
	}
	wait, err := store.Watch(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := store.Start(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Start(job.ID); !errors.Is(err, ErrInvalidJobState) {
		t.Fatalf("second Start error = %v, want ErrInvalidJobState", err)
	}
	if err := store.Succeed(job.ID, json.RawMessage(`{"ok":1}`)); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("the job context did not end with the job")
	}
	final := wait(context.Background())
	if final.State != JobSucceeded || string(final.Result) != `{"ok":1}` || final.StartedAt == nil || final.FinishedAt == nil {
		t.Fatalf("final job = %+v", final)
	}
	if _, ok := store.Get(job.ID); ok {
		t.Fatal("the store keeps a job that it must forget")
	}
	select {
	case event := <-store.Events():
		t.Fatalf("the store sent an event for a job that it does not keep: %+v", event)
	default:
	}
}

func TestJobStoreKeepsAsyncJobs(t *testing.T) {
	store := NewJobStore()
	job, _ := store.Create(context.Background(), "queue.add", true)
	if _, err := store.Start(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Fail(job.ID, Errorf(CodeFailed, "no tracks")); err != nil {
		t.Fatal(err)
	}
	got, ok := store.Get(job.ID)
	if !ok || got.State != JobFailed || got.Error.Code != CodeFailed {
		t.Fatalf("Get = %+v, %v", got, ok)
	}
	select {
	case event := <-store.Events():
		if event.Job.ID != job.ID || event.Job.State != JobFailed {
			t.Fatalf("event = %+v", event)
		}
	default:
		t.Fatal("no event for a kept job")
	}
	if err := store.Cancel(job.ID); !errors.Is(err, ErrInvalidJobState) {
		t.Fatalf("Cancel of an ended job error = %v, want ErrInvalidJobState", err)
	}
}

func TestJobStoreRejectsBadResults(t *testing.T) {
	store := NewJobStore()
	job, _ := store.Create(context.Background(), "state.get", false)
	if err := store.Succeed(job.ID, json.RawMessage(`{"ok":1}`)); !errors.Is(err, ErrInvalidJobState) {
		t.Fatalf("Succeed of a queued job error = %v, want ErrInvalidJobState", err)
	}
	_, _ = store.Start(job.ID)
	if err := store.Succeed(job.ID, json.RawMessage(`{bad`)); !errors.Is(err, ErrInvalidJobResult) {
		t.Fatalf("Succeed with bad JSON error = %v, want ErrInvalidJobResult", err)
	}
	if err := store.Fail(job.ID, nil); !errors.Is(err, ErrInvalidJobResult) {
		t.Fatalf("Fail without an error = %v, want ErrInvalidJobResult", err)
	}
	bad := &Error{Code: CodeFailed, Message: "invalid details", Data: json.RawMessage(`{`)}
	if err := store.Fail(job.ID, bad); !errors.Is(err, ErrInvalidJobResult) {
		t.Fatalf("Fail with bad JSON = %v, want ErrInvalidJobResult", err)
	}
	if err := store.Cancel("missing"); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("Cancel of a missing job error = %v, want ErrJobNotFound", err)
	}
	if _, err := store.Watch("missing"); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("Watch of a missing job error = %v, want ErrJobNotFound", err)
	}
}

func TestFinishRejectsIncompleteFailure(t *testing.T) {
	store := NewJobStore()
	job, _ := store.Create(t.Context(), "state.get", true)
	call := Call{Jobs: store, JobID: job.ID}
	call.Start()
	call.Finish(nil, &Error{Code: CodeFailed})
	if got, _ := store.Get(job.ID); got.State != JobFailed || got.Error == nil || got.Error.Code != CodeInternal {
		t.Fatalf("job after invalid failure = %+v", got)
	}
}

func TestJobStoreCancelEndsAQueuedJob(t *testing.T) {
	store := NewJobStore()
	job, _ := store.Create(context.Background(), "queue.add", true)
	ctx, _ := store.Context(job.ID)
	if err := store.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("Cancel did not end the job context")
	}
	if _, err := store.Start(job.ID); !errors.Is(err, ErrInvalidJobState) {
		t.Fatalf("Start of a canceled job error = %v, want ErrInvalidJobState", err)
	}
	got, _ := store.Get(job.ID)
	if got.State != JobCanceled || got.Error == nil || got.Error.Code != CodeCanceled {
		t.Fatalf("job = %+v", got)
	}
}

func TestJobStoreParentContextEndsTheJobContext(t *testing.T) {
	store := NewJobStore()
	parent, cancel := context.WithCancel(context.Background())
	job, _ := store.Create(parent, "queue.add", false)
	ctx, _ := store.Start(job.ID)
	cancel()
	if ctx.Err() == nil {
		t.Fatal("the job context outlived its parent")
	}
}

func TestJobStorePrunesAndEvicts(t *testing.T) {
	store := NewJobStore(WithJobStoreCapacity(2))
	store.ttl = time.Hour
	first, _ := store.Create(context.Background(), "queue.add", true)
	second, _ := store.Create(context.Background(), "queue.add", true)
	if _, err := store.Create(context.Background(), "queue.add", true); !errors.Is(err, ErrJobStoreFull) {
		t.Fatalf("Create in a full store error = %v, want ErrJobStoreFull", err)
	}
	_ = store.Cancel(first.ID)
	third, err := store.Create(context.Background(), "queue.add", true)
	if err != nil {
		t.Fatalf("Create after a job ended error = %v", err)
	}
	if _, ok := store.Get(first.ID); ok {
		t.Fatal("the store did not evict the job that ended")
	}
	store.jobs[third.ID].job.CreatedAt = second.CreatedAt
	list := store.List()
	if len(list) != 2 || list[0].ID != third.ID || list[1].ID != second.ID {
		t.Fatalf("List = %+v, want the newest first", list)
	}

	short := NewJobStore()
	short.ttl = 0
	job, _ := short.Create(context.Background(), "queue.add", true)
	_ = short.Cancel(job.ID)
	if _, err := short.Watch(job.ID); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("Watch of an expired job = %v", err)
	}
	if _, ok := short.Get(job.ID); ok {
		t.Fatal("the store keeps a job past its TTL")
	}
}

func TestJobStoreReturnsCopies(t *testing.T) {
	store := NewJobStore()
	job, _ := store.Create(context.Background(), "queue.add", true)
	_, _ = store.Start(job.ID)
	_ = store.Succeed(job.ID, json.RawMessage(`{"a":1}`))
	got, _ := store.Get(job.ID)
	got.Result[2] = 'b'
	again, _ := store.Get(job.ID)
	if string(again.Result) != `{"a":1}` {
		t.Fatalf("a change to a returned job changed the store: %s", again.Result)
	}
}

func TestJobEventPayloadTruncatesLargeResults(t *testing.T) {
	big := json.RawMessage(`{"text":"` + strings.Repeat("a", maxEventPayloadSize) + `"}`)
	event := JobEvent{Job: Job{ID: "j", Method: "lyrics.get", State: JobSucceeded, Result: big}}
	data, err := event.Payload()
	if err != nil {
		t.Fatal(err)
	}
	var decoded JobEvent
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.Truncated || decoded.Job.Result != nil || decoded.Job.ID != "j" || decoded.Job.State != JobSucceeded {
		t.Fatalf("payload = %s", data)
	}
}
