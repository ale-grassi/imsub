package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"imsub/internal/events"
)

var errTaskPanic = errors.New("background task panic")

// ErrInvalidInterval indicates that a schedule interval is not strictly positive.
var ErrInvalidInterval = errors.New("jobs: invalid interval")

// Task is a named background work unit.
type Task interface {
	Name() string
	Run(ctx context.Context) error
	Classify(err error) string
}

// Reporter is an optional Task extension that produces a per-run summary of
// work performed. Values are merged into the background_job event Fields and
// emitted as imsub_background_job_items_total counts.
type Reporter interface {
	// Report returns a fresh snapshot of the last run's counters (kind -> count)
	// and resets internal state for the next run.
	Report() map[string]int
}

// Schedule configures how a task should be run.
type Schedule struct {
	Task         Task
	InitialDelay time.Duration
	Interval     time.Duration
	// Timeout, when > 0, bounds a single task execution via context.WithTimeout.
	// Set Timeout < Interval to guarantee no overlap between runs.
	Timeout time.Duration
}

// Runner executes scheduled background tasks and emits shared job events.
type Runner struct {
	logger *slog.Logger
	events events.EventSink
	runSeq atomic.Uint64
}

// NewRunner creates a background job runner.
func NewRunner(logger *slog.Logger, sink events.EventSink) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{logger: logger, events: sink}
}

// RunScheduled runs a scheduled task until ctx is done.
func (r *Runner) RunScheduled(ctx context.Context, schedule Schedule) error {
	if schedule.Interval <= 0 {
		r.logger.Warn("background task not started: non-positive interval", "task", taskName(schedule.Task), "interval", schedule.Interval)
		return ErrInvalidInterval
	}
	if schedule.Timeout > 0 && schedule.Timeout >= schedule.Interval {
		r.logger.Warn("background task timeout >= interval; runs may overlap if timeout is not reached early", "task", taskName(schedule.Task), "timeout", schedule.Timeout, "interval", schedule.Interval)
	}
	if schedule.InitialDelay > 0 {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(schedule.InitialDelay):
		}
	}

	r.emit(ctx, events.Event{
		Name: events.NameBackgroundJobSchedule,
		Fields: map[string]string{
			"job":              taskName(schedule.Task),
			"interval_seconds": strconv.FormatFloat(schedule.Interval.Seconds(), 'f', -1, 64),
			"timeout_seconds":  strconv.FormatFloat(schedule.Timeout.Seconds(), 'f', -1, 64),
		},
	})

	r.runTask(ctx, schedule)

	ticker := time.NewTicker(schedule.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			r.runTask(ctx, schedule)
		}
	}
}

// RunOnce executes a single scheduled task immediately and synchronously.
func (r *Runner) RunOnce(ctx context.Context, schedule Schedule) {
	r.runTask(ctx, schedule)
}

func (r *Runner) runTask(ctx context.Context, schedule Schedule) {
	task := schedule.Task
	if task == nil {
		return
	}

	start := time.Now() //nolint:forbidigo // Wall-clock duration measurement.
	runID := r.nextRunID(start.UnixNano())
	startedAtUnixMS := strconv.FormatInt(start.UnixMilli(), 10)

	r.emit(ctx, events.Event{
		Name: events.NameBackgroundJobStarted,
		Fields: map[string]string{
			"job":                task.Name(),
			"run_id":             runID,
			"started_at_unix_ms": startedAtUnixMS,
		},
	})

	runCtx := events.WithBackgroundJobContext(ctx, task.Name(), runID)
	var cancel context.CancelFunc
	if schedule.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(runCtx, schedule.Timeout)
	}
	panicked, err := r.runTaskSafely(runCtx, task)
	finishedAt := time.Now() //nolint:forbidigo // Wall-clock duration measurement.
	duration := finishedAt.Sub(start)
	if cancel != nil {
		cancel()
	}

	result := "ok"
	if panicked {
		result = taskResultPanic
	} else if err != nil {
		result = task.Classify(err)
		// Override generic "failed" to "timeout" when the deadline clearly expired,
		// so callers don't each need to special-case context.DeadlineExceeded.
		if result == taskResultFailed && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			result = taskResultTimeout
		}
		r.logger.Warn("background task failed", "task", task.Name(), "error", err, "result", result)
	}

	fields := map[string]string{
		"job":                 task.Name(),
		"run_id":              runID,
		"started_at_unix_ms":  startedAtUnixMS,
		"finished_at_unix_ms": strconv.FormatInt(finishedAt.UnixMilli(), 10),
	}
	var items map[string]int
	if reporter, ok := task.(Reporter); ok {
		items = reporter.Report()
		for kind, n := range items {
			fields["items_"+kind] = strconv.Itoa(n)
		}
	}

	r.emit(ctx, events.Event{
		Name:     events.NameBackgroundJob,
		Outcome:  result,
		Fields:   fields,
		Duration: duration,
	})

	for kind, n := range items {
		r.emit(ctx, events.Event{
			Name:    events.NameBackgroundJobItems,
			Outcome: result,
			Fields:  map[string]string{"job": task.Name(), "kind": kind, "run_id": runID},
			Count:   n,
		})
	}
}

func (r *Runner) runTaskSafely(ctx context.Context, task Task) (panicked bool, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicked = true
			err = errTaskPanic
			r.logger.Error("background task panicked", "task", task.Name(), "panic", recovered, "stack", string(debug.Stack()))
		}
	}()
	if err := task.Run(ctx); err != nil {
		return false, fmt.Errorf("run task: %w", err)
	}
	return false, nil
}

func (r *Runner) emit(ctx context.Context, evt events.Event) {
	if r.events == nil {
		return
	}
	r.events.Emit(ctx, evt)
}

func taskName(task Task) string {
	if task == nil {
		return "unknown"
	}
	return task.Name()
}

// nextRunID returns a process-unique identifier for a single background job
// execution. The ID embeds the start time at nanosecond precision plus an
// in-process atomic counter for uniqueness (disambiguating runs that start in
// the same ns, and keeping IDs sortable by start time). The canonical start
// timestamp is also emitted as started_at_unix_ms on the event so dashboards
// do not need to parse the ID.
func (r *Runner) nextRunID(nowUnixNano int64) string {
	return strconv.FormatInt(nowUnixNano, 10) + "-" + strconv.FormatUint(r.runSeq.Add(1), 10)
}

// runCounts is a goroutine-safe per-run counter bag shared via pointer between
// value-receiver method calls on a Task.
type runCounts struct {
	mu sync.Mutex
	m  map[string]int
}

func newRunCounts() *runCounts {
	return &runCounts{m: make(map[string]int)}
}

func (c *runCounts) reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m = make(map[string]int)
}

func (c *runCounts) add(kind string, n int) {
	if c == nil || n == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = make(map[string]int)
	}
	c.m[kind] += n
}

func (c *runCounts) inc(kind string) { c.add(kind, 1) }

// snapshot returns the current counters and resets state.
func (c *runCounts) snapshot() map[string]int {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int, len(c.m))
	maps.Copy(out, c.m)
	c.m = make(map[string]int)
	return out
}
