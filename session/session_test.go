package session

import (
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionCallsCloseOnEOF(t *testing.T) {
	pr, pw := io.Pipe()
	var closeCount atomic.Int32
	closedCh := make(chan struct{})

	s := NewSession("test-eof-session", "test-host", pr, io.Discard, func() error {
		if closeCount.Add(1) == 1 {
			close(closedCh)
		}
		pr.Close()
		return nil
	}, nil)
	GlobalManager.Add(s)

	// Simulate user typing "exit" -> remote stdout returns io.EOF.
	pw.Close()

	select {
	case <-closedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected CloseFunc to be called when session exits with io.EOF")
	}

	// Explicit Close() afterwards must be idempotent.
	s.Close()
	if got := closeCount.Load(); got != 1 {
		t.Fatalf("expected CloseFunc to be called exactly once, got %d", got)
	}
	if GlobalManager.Get("test-eof-session") != nil {
		t.Fatal("expected session to be removed from GlobalManager")
	}
}

func TestSessionCloseAbortsRetry(t *testing.T) {
	pr, pw := io.Pipe()
	var closeCount atomic.Int32
	var retryCount atomic.Int32

	s := NewSession("test-retry-abort", "test-host", pr, io.Discard, func() error {
		closeCount.Add(1)
		pr.Close()
		return nil
	}, nil)
	s.RetryFunc = func() (io.Reader, io.Writer, error) {
		retryCount.Add(1)
		return nil, nil, errors.New("network down")
	}
	GlobalManager.Add(s)

	// Trigger non-EOF read error so s.run() enters the retry wait.
	pw.CloseWithError(errors.New("connection reset"))
	time.Sleep(50 * time.Millisecond)

	// Closing the session should abort retries immediately.
	s.Close()
	GlobalManager.Remove("test-retry-abort")

	if got := closeCount.Load(); got != 1 {
		t.Fatalf("expected CloseFunc to be called once, got %d", got)
	}
	if s.UpdateFuncs(func() error { return nil }, nil) {
		t.Fatal("expected UpdateFuncs to return false after Close")
	}
	if got := retryCount.Load(); got != 0 {
		t.Fatalf("expected RetryFunc not to be called after immediate Close, got %d", got)
	}
}
