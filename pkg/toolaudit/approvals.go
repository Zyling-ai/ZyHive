package toolaudit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ApprovalEntry records one tool-approval lifecycle transition (request,
// approve, deny, expire) as an append-only JSONL record.
type ApprovalEntry struct {
	Timestamp string         `json:"ts"`
	Type      string         `json:"type"`
	AgentID   string         `json:"agentId,omitempty"`
	SessionID string         `json:"sessionId,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
}

// ApprovalLog persists approval decisions to daily JSONL files under dir.
type ApprovalLog struct {
	dir string
	mu  sync.Mutex
}

// NewApprovalLog initializes a daily-rotated JSONL approval audit log under dir.
func NewApprovalLog(dir string) (*ApprovalLog, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &ApprovalLog{dir: dir}, nil
}

// Append writes one approval event to today's audit-YYYY-MM-DD.jsonl file.
func (l *ApprovalLog) Append(entry ApprovalEntry) error {
	if l == nil {
		return nil
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()

	name := "audit-" + time.Now().UTC().Format("2006-01-02") + ".jsonl"
	f, err := os.OpenFile(filepath.Join(l.dir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(line)
	return err
}
