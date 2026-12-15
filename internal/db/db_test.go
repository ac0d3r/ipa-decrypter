package db

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestTaskTimestampsAndLogs(t *testing.T) {
	d := openTest(t)
	task := Task{ID: "t1", Status: TaskQueued}
	if err := d.CreateTask(&task); err != nil {
		t.Fatal(err)
	}
	if task.CreatedAt.IsZero() || task.CreatedAt.Location() != time.UTC {
		t.Fatalf("CreatedAt = %v, want non-zero UTC", task.CreatedAt)
	}
	created := task.UpdatedAt

	time.Sleep(2 * time.Millisecond)
	task.Status = TaskFailed
	if err := d.UpdateTask(&task); err != nil {
		t.Fatal(err)
	}
	if !task.UpdatedAt.After(created) {
		t.Fatalf("UpdatedAt not advanced by Save: %v <= %v", task.UpdatedAt, created)
	}

	got, err := d.GetTask("t1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Logs == nil {
		t.Fatal("Logs = nil, want empty slice")
	}
	if !got.Finished() {
		t.Fatalf("Finished() = false for status %q", got.Status)
	}
}

func TestDuplicateUsernameTranslated(t *testing.T) {
	d := openTest(t)
	if err := d.CreateUser(&User{ID: "u1", Username: "alice"}); err != nil {
		t.Fatal(err)
	}
	err := d.CreateUser(&User{ID: "u2", Username: "alice"})
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("err = %v, want gorm.ErrDuplicatedKey", err)
	}
}
