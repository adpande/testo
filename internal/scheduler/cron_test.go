package scheduler

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseScheduleAndNext(t *testing.T) {
	base := time.Date(2026, 12, 29, 8, 10, 0, 0, time.UTC) // Tuesday

	s, err := ParseSchedule("*/15 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	got := s.Next(base)
	want := time.Date(2026, 12, 29, 8, 15, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}

	s2, err := ParseSchedule("0 9 * * 1-5")
	if err != nil {
		t.Fatal(err)
	}
	want2 := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	if got := s2.Next(base); !got.Equal(want2) {
		t.Fatalf("expected %v, got %v", want2, got)
	}

	s3, err := ParseSchedule("@every 30m")
	if err != nil {
		t.Fatal(err)
	}
	if got := s3.Next(base); !got.Equal(base.Add(30 * time.Minute)) {
		t.Fatalf("unexpected @every next: %v", got)
	}

	if _, err := ParseSchedule("bad expr"); err == nil {
		t.Fatalf("expected error for invalid cron")
	}
	if _, err := ParseSchedule("@every 10s"); err == nil {
		t.Fatalf("expected error for interval < 1m")
	}
}

func TestStoreCRUDAndDue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schedules.json")
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}

	job, err := store.Add("Nightly Auth", "@daily", "1_auth", []string{"1_auth/1_login"})
	if err != nil {
		t.Fatal(err)
	}
	if len(store.List()) != 1 || !job.Enabled {
		t.Fatalf("unexpected job list: %+v", store.List())
	}

	// Reload from disk.
	store2, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(store2.List()) != 1 || store2.List()[0].Name != "Nightly Auth" {
		t.Fatalf("expected persisted job after reload")
	}

	// Advance clock past next run -> fires once.
	nextTime, err := time.Parse(time.RFC3339, job.NextRunAt)
	if err != nil {
		t.Fatal(err)
	}
	due := store2.DueJobs(nextTime.Add(time.Second))
	if len(due) != 1 || due[0].ID != job.ID {
		t.Fatalf("expected job to be due, got %+v", due)
	}
	if again := store2.DueJobs(nextTime.Add(2 * time.Second)); len(again) != 0 {
		t.Fatalf("expected job not to double-fire, got %+v", again)
	}

	// Disable and delete.
	toggled, err := store2.Toggle(job.ID, false)
	if err != nil || toggled.Enabled {
		t.Fatalf("expected job disabled: %+v, %v", toggled, err)
	}
	if err := store2.Delete(job.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if len(store2.List()) != 0 {
		t.Fatalf("expected empty store after delete")
	}
}
