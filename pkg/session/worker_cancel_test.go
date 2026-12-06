package session

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestSessionWorker_CancelCurrentAbortsAndAllowsNextTurn(t *testing.T) {
	pool := NewWorkerPool()
	defer pool.StopAll()

	w := pool.GetOrCreate("agent-1", "ses-cancel")
	started := make(chan struct{})
	cancelled := make(chan struct{})

	err := w.Enqueue(RunRequest{
		AgentID:   "agent-1",
		SessionID: "ses-cancel",
		Message:   "slow turn",
		RunFn: func(ctx context.Context, sid, _ string, bc *Broadcaster) error {
			close(started)
			<-ctx.Done()
			close(cancelled)
			data, _ := json.Marshal(map[string]any{"type": "cancelled", "sessionId": sid})
			bc.Publish(BroadcastEvent{Type: "cancelled", Data: data})
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	<-started
	if !w.CancelCurrent() {
		t.Fatal("expected CancelCurrent to return true for active turn")
	}

	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for turn context cancellation")
	}

	// Wait briefly for worker defer cleanup so next turn can be enqueued immediately
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !w.IsBusy() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	done2 := make(chan struct{})
	err = w.Enqueue(RunRequest{
		AgentID:   "agent-1",
		SessionID: "ses-cancel",
		Message:   "second turn",
		RunFn: func(_ context.Context, sid, _ string, bc *Broadcaster) error {
			data, _ := json.Marshal(map[string]any{"type": "done", "sessionId": sid})
			bc.Publish(BroadcastEvent{Type: "done", Data: data})
			close(done2)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("second Enqueue after cancel failed: %v", err)
	}

	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("second turn did not complete")
	}
}
