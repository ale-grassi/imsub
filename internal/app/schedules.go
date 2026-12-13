package app

import (
	"time"

	"imsub/internal/jobs"
)

// DefaultBackupInterval is the default cadence used for optional Redis backups
// when documenting or displaying schedules without a loaded runtime config.
const DefaultBackupInterval = 6 * time.Hour

// ScheduleSpec describes the canonical timing configuration for one background job.
type ScheduleSpec struct {
	Name         string
	InitialDelay time.Duration
	Interval     time.Duration
	Timeout      time.Duration
	Optional     bool
}

// DefaultScheduleSpecs returns the ordered schedule table shared by runtime
// startup, documentation generation, and the local simulator.
func DefaultScheduleSpecs(backupInterval time.Duration) []ScheduleSpec {
	if backupInterval <= 0 {
		backupInterval = DefaultBackupInterval
	}
	return []ScheduleSpec{
		{Name: "reconcile_eventsubs", InitialDelay: 30 * time.Second, Interval: 1 * time.Hour, Timeout: 10 * time.Minute},
		{Name: "reconcile_subscribers", InitialDelay: 60 * time.Second, Interval: 15 * time.Minute, Timeout: 10 * time.Minute},
		{Name: "reconcile_blocklists", InitialDelay: 90 * time.Second, Interval: 1 * time.Hour, Timeout: 10 * time.Minute},
		{Name: "integrity_audit", InitialDelay: 120 * time.Second, Interval: 24 * time.Hour, Timeout: 15 * time.Minute},
		{Name: "cleanup_stale_creators", InitialDelay: 180 * time.Second, Interval: 24 * time.Hour, Timeout: 15 * time.Minute},
		{Name: "cleanup_dead_groups", InitialDelay: 240 * time.Second, Interval: 24 * time.Hour, Timeout: 15 * time.Minute},
		{Name: "enforce_group_grace_policy", InitialDelay: 120 * time.Second, Interval: 3 * time.Hour, Timeout: 15 * time.Minute},
		{Name: "enforce_group_kick_policy", InitialDelay: 60 * time.Second, Interval: 15 * time.Minute, Timeout: 10 * time.Minute},
		{Name: "sync_member_tags", InitialDelay: 90 * time.Second, Interval: 1 * time.Hour, Timeout: 10 * time.Minute},
		{Name: "process_subscription_end_grace", Interval: 15 * time.Minute, Timeout: 10 * time.Minute},
		{Name: "process_member_cleanup_jobs", Interval: 3 * time.Minute, Timeout: 45 * time.Second},
		{Name: "sync_product_metrics_snapshot", InitialDelay: 60 * time.Second, Interval: 30 * time.Minute, Timeout: 2 * time.Minute},
		{Name: "creator_metrics_snapshot", InitialDelay: 60 * time.Second, Interval: 1 * time.Hour, Timeout: 4 * time.Minute},
		{Name: "privacy_retention", InitialDelay: 300 * time.Second, Interval: 12 * time.Hour, Timeout: 2 * time.Hour},
		{Name: "backup_redis", InitialDelay: 30 * time.Second, Interval: backupInterval, Timeout: 25 * time.Minute, Optional: true},
	}
}

func bindSchedules(specs []ScheduleSpec, tasks []jobs.Task, jitter func(time.Duration) time.Duration) []jobs.Schedule {
	byName := make(map[string]jobs.Task, len(tasks))
	for _, task := range tasks {
		if task == nil {
			continue
		}
		byName[task.Name()] = task
	}
	out := make([]jobs.Schedule, 0, len(specs))
	for _, spec := range specs {
		task, ok := byName[spec.Name]
		if !ok {
			continue
		}
		delay := spec.InitialDelay
		if jitter != nil {
			delay = jitter(delay)
		}
		out = append(out, jobs.Schedule{
			Task:         task,
			InitialDelay: delay,
			Interval:     spec.Interval,
			Timeout:      spec.Timeout,
		})
	}
	return out
}
