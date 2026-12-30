package scheduler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseSchedule_StandardCron(t *testing.T) {
	sched, err := ParseSchedule("0 22 * * *")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cron, ok := sched.(*StandardCronSchedule)
	if !ok {
		t.Fatalf("expected *StandardCronSchedule, got %T", sched)
	}

	testTime := time.Date(2026, 10, 30, 22, 0, 0, 0, time.UTC)
	if !cron.Matches(testTime) {
		t.Errorf("expected match at 22:00, got false")
	}

	nonMatchTime := time.Date(2026, 10, 30, 22, 1, 0, 0, time.UTC)
	if cron.Matches(nonMatchTime) {
		t.Errorf("expected no match at 22:01, got true")
	}

	fromTime := time.Date(2026, 10, 30, 10, 15, 0, 0, time.UTC)
	next := cron.Next(fromTime)
	expectedNext := time.Date(2026, 10, 30, 22, 0, 0, 0, time.UTC)
	if !next.Equal(expectedNext) {
		t.Errorf("expected next at %v, got %v", expectedNext, next)
	}
}

func TestParseSchedule_WallClockTime(t *testing.T) {
	specs := []string{"22:00", "at 22:00", "09:30"}
	for _, spec := range specs {
		sched, err := ParseSchedule(spec)
		if err != nil {
			t.Errorf("failed to parse '%s': %v", spec, err)
			continue
		}
		wc, ok := sched.(*WallClockDailySchedule)
		if !ok {
			t.Errorf("expected *WallClockDailySchedule for '%s', got %T", spec, sched)
		}
		if spec == "22:00" && (wc.hour != 22 || wc.minute != 0) {
			t.Errorf("expected 22:00, got %d:%d", wc.hour, wc.minute)
		}
	}

	sched, _ := ParseSchedule("at 22:00")
	now := time.Date(2026, 10, 30, 21, 0, 0, 0, time.UTC)
	next := sched.Next(now)
	expected := time.Date(2026, 10, 30, 22, 0, 0, 0, time.UTC)
	if !next.Equal(expected) {
		t.Errorf("expected next %v, got %v", expected, next)
	}

	// If past 22:00, next should be tomorrow
	late := time.Date(2026, 10, 30, 22, 30, 0, 0, time.UTC)
	nextDay := sched.Next(late)
	expectedTomorrow := time.Date(2026, 10, 31, 22, 0, 0, 0, time.UTC)
	if !nextDay.Equal(expectedTomorrow) {
		t.Errorf("expected next %v, got %v", expectedTomorrow, nextDay)
	}
}

func TestParseSchedule_Interval(t *testing.T) {
	sched, err := ParseSchedule("every 2h")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	interval, ok := sched.(*IntervalSchedule)
	if !ok {
		t.Fatalf("expected *IntervalSchedule, got %T", sched)
	}
	if interval.duration != 2*time.Hour {
		t.Errorf("expected 2h, got %v", interval.duration)
	}

	now := time.Now()
	next := interval.Next(now)
	if next.Sub(now) != 2*time.Hour {
		t.Errorf("expected 2h difference, got %v", next.Sub(now))
	}
}

func TestParseSchedule_Macros(t *testing.T) {
	macros := []string{"@hourly", "@daily", "@midnight", "@weekly", "@monthly"}
	for _, m := range macros {
		sched, err := ParseSchedule(m)
		if err != nil {
			t.Errorf("failed to parse macro '%s': %v", m, err)
		}
		if sched == nil {
			t.Errorf("nil schedule for '%s'", m)
		}
	}
}

func TestParseSchedule_Errors(t *testing.T) {
	badSpecs := []string{
		"",
		"invalid",
		"* * * *",     // 4 fields
		"* * * * * *", // 6 fields
		"65 * * * *",  // minute out of bounds
		"* 25 * * *",  // hour out of bounds
		"every 10s",   // below 1m
		"at 25:00",    // hour out of bounds
	}
	for _, spec := range badSpecs {
		_, err := ParseSchedule(spec)
		if err == nil {
			t.Errorf("expected error for '%s', got nil", spec)
		}
	}
}

func TestScheduler_CRUDAndRun(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "unjess_sched_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	storePath := filepath.Join(tempDir, "schedules.json")

	executedTaskID := ""
	mockExecutor := TaskExecutorFunc(func(ctx context.Context, task *ScheduledTask) (string, error) {
		executedTaskID = task.ID
		if task.Action == "fail" {
			return "", errors.New("simulated execution error")
		}
		return "watchdog healthy: 0 errors", nil
	})

	s := NewScheduler(storePath, mockExecutor)

	// 1. Add Task
	task := ScheduledTask{
		Title:          "Nightly Health Watchdog",
		CronExpression: "0 22 * * *",
		Workspace:      "/path/to/repo",
		Action:         "watchdog",
		Enabled:        true,
	}

	created, err := s.AddTask(task)
	if err != nil {
		t.Fatalf("AddTask failed: %v", err)
	}
	if created.ID == "" {
		t.Errorf("expected generated ID")
	}
	if created.NextRunAt == nil {
		t.Errorf("expected NextRunAt to be calculated")
	}

	// 2. List Tasks
	list := s.ListTasks()
	if len(list) != 1 {
		t.Fatalf("expected 1 task in list, got %d", len(list))
	}
	if list[0].Title != "Nightly Health Watchdog" {
		t.Errorf("expected title 'Nightly Health Watchdog', got '%s'", list[0].Title)
	}

	// 3. Get Task
	retrieved, exists := s.GetTask(created.ID)
	if !exists {
		t.Fatalf("task not found by ID")
	}
	if retrieved.Action != "watchdog" {
		t.Errorf("expected action 'watchdog', got '%s'", retrieved.Action)
	}

	// 4. Update Task
	updated, err := s.UpdateTask(created.ID, map[string]any{
		"title":           "Nightly Code Inspector",
		"cron_expression": "every 1h",
	})
	if err != nil {
		t.Fatalf("UpdateTask failed: %v", err)
	}
	if updated.Title != "Nightly Code Inspector" {
		t.Errorf("expected updated title, got '%s'", updated.Title)
	}
	if updated.CronExpression != "every 1h" {
		t.Errorf("expected updated cron expression, got '%s'", updated.CronExpression)
	}

	// 5. Toggle Task
	toggled, err := s.ToggleTask(created.ID)
	if err != nil {
		t.Fatalf("ToggleTask failed: %v", err)
	}
	if toggled.Enabled != false {
		t.Errorf("expected task to be disabled")
	}
	if toggled.NextRunAt != nil {
		t.Errorf("expected NextRunAt to be nil when disabled")
	}

	// Re-enable
	toggled2, _ := s.ToggleTask(created.ID)
	if !toggled2.Enabled {
		t.Errorf("expected task to be re-enabled")
	}
	if toggled2.NextRunAt == nil {
		t.Errorf("expected NextRunAt when enabled")
	}

	// 6. Run Task Now
	ran, err := s.RunTaskNow(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("RunTaskNow failed: %v", err)
	}
	if ran.LastStatus != "success" {
		t.Errorf("expected status 'success', got '%s'", ran.LastStatus)
	}
	if ran.LastOutput != "watchdog healthy: 0 errors" {
		t.Errorf("unexpected output: %s", ran.LastOutput)
	}
	if executedTaskID != created.ID {
		t.Errorf("expected executed task ID '%s', got '%s'", created.ID, executedTaskID)
	}

	// 7. Verify Persistence (re-instantiate scheduler)
	s2 := NewScheduler(storePath, mockExecutor)
	list2 := s2.ListTasks()
	if len(list2) != 1 {
		t.Fatalf("expected 1 task reloaded from disk, got %d", len(list2))
	}
	if list2[0].LastStatus != "success" {
		t.Errorf("expected reloaded status 'success', got '%s'", list2[0].LastStatus)
	}

	// 8. Delete Task
	deleted := s2.DeleteTask(created.ID)
	if !deleted {
		t.Errorf("expected task to be deleted")
	}
	if len(s2.ListTasks()) != 0 {
		t.Errorf("expected 0 tasks after deletion")
	}
}

func TestStandardCronSchedule_VixieDOMDOWOrSemantics(t *testing.T) {
	// "0 9 15 * 1": 09:00 on the 15th of the month OR every Monday (weekday 1).
	sched, err := ParseSchedule("0 9 15 * 1")
	if err != nil {
		t.Fatalf("ParseSchedule failed: %v", err)
	}

	// 2026-12-15 is a Tuesday (Matches DOM=15, does NOT match DOW=Monday) -> MUST match (OR).
	domOnly := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	if domOnly.Weekday() != time.Tuesday {
		t.Fatalf("sanity check failed: 2026-12-15 is %v", domOnly.Weekday())
	}
	if !sched.Matches(domOnly) {
		t.Errorf("expected Vixie OR match on DOM-only date %v", domOnly)
	}

	// 2026-12-14 is a Monday (Matches DOW=Monday, does NOT match DOM=15) -> MUST match (OR).
	dowOnly := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	if dowOnly.Weekday() != time.Monday {
		t.Fatalf("sanity check failed: 2026-12-14 is %v", dowOnly.Weekday())
	}
	if !sched.Matches(dowOnly) {
		t.Errorf("expected Vixie OR match on DOW-only date %v", dowOnly)
	}

	// 2026-12-16 is a Wednesday (neither 15th nor Monday) -> MUST NOT match.
	neither := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	if sched.Matches(neither) {
		t.Errorf("expected no match on %v (neither 15th nor Monday)", neither)
	}

	// Next() starting Sunday 2026-12-13 10:00 should pick Monday 2026-12-14 09:00, not wait for a Monday the 15th.
	from := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	gotNext := sched.Next(from)
	wantNext := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	if !gotNext.Equal(wantNext) {
		t.Errorf("expected Next=%v, got %v", wantNext, gotNext)
	}

	// Only DOW restricted: "0 9 * * 1" must NOT match Tuesday 15th.
	dowOnlySched, _ := ParseSchedule("0 9 * * 1")
	if dowOnlySched.Matches(domOnly) {
		t.Errorf("expected DOW-only schedule not to match Tuesday 15th")
	}
	if !dowOnlySched.Matches(dowOnly) {
		t.Errorf("expected DOW-only schedule to match Monday 14th")
	}

	// Only DOM restricted: "0 9 15 * *" must NOT match Monday 14th.
	domOnlySched, _ := ParseSchedule("0 9 15 * *")
	if domOnlySched.Matches(dowOnly) {
		t.Errorf("expected DOM-only schedule not to match Monday 14th")
	}
	if !domOnlySched.Matches(domOnly) {
		t.Errorf("expected DOM-only schedule to match Tuesday 15th")
	}
}

func TestScheduler_InFlightPreventsOverlapForkBomb(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "schedules.json")

	var activeCount int32
	var maxConcurrent int32
	var totalRuns int32
	started := make(chan struct{}, 5)
	release := make(chan struct{})

	execFn := TaskExecutorFunc(func(ctx context.Context, task *ScheduledTask) (string, error) {
		cur := atomic.AddInt32(&activeCount, 1)
		defer atomic.AddInt32(&activeCount, -1)
		for {
			prev := atomic.LoadInt32(&maxConcurrent)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxConcurrent, prev, cur) {
				break
			}
		}
		atomic.AddInt32(&totalRuns, 1)
		started <- struct{}{}
		select {
		case <-release:
			return "done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})

	s := NewScheduler(storePath, execFn)
	created, err := s.AddTask(ScheduledTask{
		Title:          "Slow Task",
		CronExpression: "every 1m",
		Action:         "watchdog",
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Force NextRunAt to the past so multiple consecutive ticks see it as due.
	past := time.Now().Add(-5 * time.Minute)
	s.mu.Lock()
	s.tasks[created.ID].NextRunAt = &past
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Fire 5 overlapping scheduler ticks rapidly.
	s.checkAndTriggerPendingTasks(ctx, time.Now())
	<-started

	for i := 0; i < 4; i++ {
		// Even if something reset NextRunAt to past while still running, inFlight blocks re-entry.
		s.mu.Lock()
		p := time.Now().Add(-1 * time.Minute)
		s.tasks[created.ID].NextRunAt = &p
		s.mu.Unlock()
		s.checkAndTriggerPendingTasks(ctx, time.Now())
	}

	// Manual RunTaskNow while in flight must also be rejected.
	if _, err := s.RunTaskNow(ctx, created.ID); err == nil {
		t.Errorf("expected RunTaskNow to reject overlapping execution while task is in flight")
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.RLock()
		stillRunning := s.inFlight[created.ID]
		s.mu.RUnlock()
		if !stillRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if got := atomic.LoadInt32(&maxConcurrent); got != 1 {
		t.Errorf("expected max concurrent runs == 1, got %d", got)
	}
	if got := atomic.LoadInt32(&totalRuns); got != 1 {
		t.Errorf("expected total runs == 1 across overlapping ticks, got %d", got)
	}

	// After completion, inFlight is cleared so a subsequent RunTaskNow succeeds.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-started
	}()
	if _, err := s.RunTaskNow(ctx, created.ID); err != nil {
		t.Fatalf("expected subsequent RunTaskNow after completion to succeed, got: %v", err)
	}
	wg.Wait()
}

func TestScheduler_ContextCancellationSkipsTrigger(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "schedules.json")
	var runs int32
	s := NewScheduler(storePath, TaskExecutorFunc(func(ctx context.Context, task *ScheduledTask) (string, error) {
		atomic.AddInt32(&runs, 1)
		return "ok", nil
	}))
	created, err := s.AddTask(ScheduledTask{
		Title:          "Cancel Test",
		CronExpression: "every 1m",
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-5 * time.Minute)
	s.mu.Lock()
	s.tasks[created.ID].NextRunAt = &past
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	s.checkAndTriggerPendingTasks(ctx, time.Now())
	if _, err := s.RunTaskNow(ctx, created.ID); !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled from RunTaskNow with cancelled ctx, got %v", err)
	}
	if got := atomic.LoadInt32(&runs); got != 0 {
		t.Errorf("expected 0 runs after ctx cancellation, got %d", got)
	}
}

func TestScheduler_RelocateWorkspace(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "schedules.json")
	s := NewScheduler(storePath, nil)
	oldDir := filepath.Join(t.TempDir(), "old")
	newDir := filepath.Join(t.TempDir(), "new")
	otherDir := filepath.Join(t.TempDir(), "other")

	t1, err := s.AddTask(ScheduledTask{Title: "Move Me", CronExpression: "every 1h", Workspace: oldDir, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := s.AddTask(ScheduledTask{Title: "Keep Me", CronExpression: "every 1h", Workspace: otherDir, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	moved := s.RelocateWorkspace(oldDir, newDir)
	if moved != 1 {
		t.Fatalf("expected moved=1, got %d", moved)
	}

	s2 := NewScheduler(storePath, nil)
	if got := s2.tasks[t1.ID].Workspace; filepath.Clean(got) != filepath.Clean(newDir) {
		t.Fatalf("expected persisted relocated workspace=%s, got %s", newDir, got)
	}
	if got := s2.tasks[t2.ID].Workspace; filepath.Clean(got) != filepath.Clean(otherDir) {
		t.Fatalf("expected unrelated workspace=%s untouched, got %s", otherDir, got)
	}
}
