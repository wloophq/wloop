package task_test

import (
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/task"
)

func TestADateDueIsItsWholeDay(t *testing.T) {
	brt := time.FixedZone("BRT", -3*3600)
	friday := time.Date(2026, 10, 23, 0, 0, 0, 0, brt)
	due, ok := task.ParseDue("2026-10-23", brt)
	if !ok || !due.Equal(friday) {
		t.Fatalf("ParseDue = %v, %v; want the day's midnight %v", due, ok, friday)
	}
	if got, want := task.OverdueFrom(due, brt), friday.AddDate(0, 0, 1); !got.Equal(want) {
		t.Errorf("a date is overdue from %v, want the end of its day %v", got, want)
	}
	if got := task.OverdueFrom(due, time.UTC); !got.Equal(due) {
		t.Errorf("a midnight of another zone is overdue from %v, want the instant itself", got)
	}
	timed, ok := task.ParseDue("2026-10-23T16:00:00-03:00", brt)
	if !ok || !task.OverdueFrom(timed, brt).Equal(timed) {
		t.Errorf("a timed due is overdue from %v, want %v", task.OverdueFrom(timed, brt), timed)
	}
	if _, ok := task.ParseDue("Friday", brt); ok {
		t.Error("a deadline in words parsed")
	}
	if !task.OverdueFrom(time.Time{}, brt).IsZero() {
		t.Error("no due is overdue from some time")
	}
}
