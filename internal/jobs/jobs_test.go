package jobs

import (
	"context"
	"errors"
	"testing"
	"time"
)

func waitFinished(t *testing.T, r *Runner, name string) State {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := r.Status(name); !st.Running && !st.Finished.IsZero() {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the job did not finish")
	return State{}
}

func TestJobRunsOnceAndKeepsItsResult(t *testing.T) {
	r := New()
	release := make(chan struct{})
	if !r.Start("gen", func(context.Context) (string, error) { <-release; return "added 3", nil }) {
		t.Fatal("the first start must run")
	}
	if r.Start("gen", func(context.Context) (string, error) { return "", nil }) {
		t.Error("a second start while running must be refused")
	}
	close(release)
	st := waitFinished(t, r, "gen")
	if st.Failed || st.Message != "added 3" || !st.Unseen {
		t.Errorf("state = %+v", st)
	}
}

func TestJobErrorsAreKept(t *testing.T) {
	r := New()
	r.Start("gen", func(context.Context) (string, error) { return "", errors.New("provider down") })
	st := waitFinished(t, r, "gen")
	if !st.Failed || st.Message != "provider down" {
		t.Errorf("state = %+v", st)
	}
}

func TestAcknowledgeReportsOnce(t *testing.T) {
	r := New()
	r.Start("gen", func(context.Context) (string, error) { return "ok", nil })
	waitFinished(t, r, "gen")
	if !r.Acknowledge("gen") {
		t.Error("the first acknowledgement must report the result")
	}
	if r.Acknowledge("gen") {
		t.Error("a result must be reported only once, so pages do not refresh forever")
	}
}
