package orchestrator

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// EventRecorder is the persistence port behind EventLogger: it appends a row
// to request_events. The real implementation (data layer, W1-02) writes via
// sqlc queries against the request_events table (migration 005). Defining it
// here keeps the orchestrator free of a data-layer import and lets tests use
// the in-memory implementation below.
type EventRecorder interface {
	RecordEvent(ctx context.Context, requestID int64, fromStatus, toStatus *string, actor string, occurredAt time.Time, message string) error
}

// eventLogger is the default EventLogger: it adapts EventLogger.LogEvent's
// map[string]any context down to the row-level fields the recorder persists,
// and stamps occurredAt with wall-clock now(). The from/to pair becomes the
// row's from_status / to_status (nullable for non-transition log calls).
type eventLogger struct {
	recorder EventRecorder
}

// NewEventLogger binds an EventLogger to a recorder. Used by wire.
func NewEventLogger(recorder EventRecorder) EventLogger {
	return &eventLogger{recorder: recorder}
}

// LogEvent implements EventLogger. from / to are passed as pointers to the
// recorder so it can store NULL when either side of the transition is absent
// (e.g. a pure log line that is not a state_transition).
func (l *eventLogger) LogEvent(ctx context.Context, requestID int64, from, to, actor string, contextMap map[string]any) error {
	var fromPtr, toPtr *string
	if from != "" {
		fromPtr = strPtr(from)
	}
	if to != "" {
		toPtr = strPtr(to)
	}
	// W25 fix: the failure cause (contextMap["error"]) used to be dropped
	// here — request_events carried only "from -> to" so the UI could never
	// show WHY a plan/apply failed. Build "from -> to | cause-tail" instead.
	msg := fmt.Sprintf("%s -> %s", from, to)
	if cause, ok := contextMap["error"].(string); ok && cause != "" {
		// Runner already bounds plan/apply failures via headTail; keep enough
		// to retain the preserved head (the concrete API error). W30 C2:
		// local absolute paths are scrubbed from the user-facing copy (server
		// logs keep the raw text for operators).
		msg += " | " + ScrubPaths(tailRunes(cause, 1600))
	}
	return l.recorder.RecordEvent(ctx, requestID, fromPtr, toPtr, actor, time.Now(), msg)
}

// tailRunes keeps the last n runes of s (error tails matter more than heads).
func tailRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "..." + string(r[len(r)-n:])
}

func strPtr(s string) *string { return &s }

// MemEventRecorder is an in-memory EventRecorder for tests. It records every
// call in order behind a mutex so concurrent Pipeline / ApprovalService code
// can be asserted on deterministically. It never returns an error.
type MemEventRecorder struct {
	mu      sync.Mutex
	Events  []RecordedEvent
	FailErr error // if non-nil, RecordEvent returns it (for error-path tests)
}

// RecordedEvent is one row as captured by MemEventRecorder. Time is captured
// for ordering assertions; the from/to pointers mirror the row schema.
type RecordedEvent struct {
	RequestID  int64
	FromStatus *string
	ToStatus   *string
	Actor      string
	OccurredAt time.Time
	Message    string
}

// RecordEvent appends to the in-memory log. Thread-safe.
func (m *MemEventRecorder) RecordEvent(_ context.Context, requestID int64, from, to *string, actor string, occurredAt time.Time, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailErr != nil {
		return m.FailErr
	}
	m.Events = append(m.Events, RecordedEvent{
		RequestID:  requestID,
		FromStatus: from,
		ToStatus:   to,
		Actor:      actor,
		OccurredAt: occurredAt,
		Message:    message,
	})
	return nil
}

// Last returns the most recently recorded event, or nil if none. Useful for
// terse assertions in tests.
func (m *MemEventRecorder) Last() *RecordedEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.Events) == 0 {
		return nil
	}
	e := m.Events[len(m.Events)-1]
	return &e
}

// Count returns the number of recorded events. Thread-safe.
func (m *MemEventRecorder) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Events)
}

// ScrubPaths collapses Windows absolute paths in user-facing event text down
// to their final segment (keeps stack context, drops host filesystem layout
// like E:\Iac\...\terramate.exe). Two passes: (1) drive-prefixed paths
// (D:\develop tools\...terraform.exe — spaces stop the match mid-path), then
// (2) the leftover backslash fragments (tools\terramate\terraform.exe).
//
// Exported so the API layer can run client-bound messages (error strings the
// UI renders as toasts) through the SAME scrubber as timeline events.
var windowsPathRe = regexp.MustCompile(`[A-Za-z]:\\[^\s"]*`)

var backslashFragmentRe = regexp.MustCompile(`[^\s":\\]+(?:\\[^\s":\\]*)+`)

func ScrubPaths(s string) string {
	basename := func(m string) string {
		// Trailing separators/colons are common in error text ("E:\repo:"),
		// and a bare LastIndexAny would return the match unchanged.
		m = strings.TrimRight(m, `\/:`)
		i := strings.LastIndexAny(m, `\/:`)
		if i < 0 || i == len(m)-1 {
			return m
		}
		return m[i+1:]
	}
	s = windowsPathRe.ReplaceAllStringFunc(s, basename)
	return backslashFragmentRe.ReplaceAllStringFunc(s, basename)
}
