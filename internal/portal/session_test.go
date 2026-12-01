package portal

import (
	"fmt"
	"testing"
	"time"
)

func TestIssueSessionReusesSameAccountAndHost(t *testing.T) {
	s := &Server{sessions: map[string]session{}}
	first, err := s.issueSession(42, "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	before := s.sessions[first]
	s.mu.Unlock()

	time.Sleep(time.Millisecond)
	second, err := s.issueSession(42, "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Fatalf("same account/host created a second session: %q -> %q", first, second)
	}
	s.mu.Lock()
	after := s.sessions[second]
	count := len(s.sessions)
	s.mu.Unlock()
	if count != 1 {
		t.Fatalf("sessions=%d, want 1", count)
	}
	if !after.expires.After(before.expires) {
		t.Fatalf("session expiry was not extended: before=%v after=%v", before.expires, after.expires)
	}
}

func TestIssueSessionEvictsOldestAtCapacity(t *testing.T) {
	s := &Server{sessions: map[string]session{}}
	now := time.Now()
	for i := 0; i < 1024; i++ {
		s.sessions[fmt.Sprintf("old-%04d", i)] = session{
			uid:     int64(i + 1),
			host:    fmt.Sprintf("192.0.2.%d", i%250+1),
			expires: now.Add(time.Duration(i+1) * time.Second),
		}
	}
	token, err := s.issueSession(9999, "198.51.100.1")
	if err != nil {
		t.Fatal(err)
	}
	if token == "" {
		t.Fatal("capacity should evict an old session instead of failing")
	}
	if len(s.sessions) != 1024 {
		t.Fatalf("sessions=%d, want 1024", len(s.sessions))
	}
	if _, ok := s.sessions["old-0000"]; ok {
		t.Fatal("oldest session was not evicted")
	}
	if _, ok := s.sessions[token]; !ok {
		t.Fatal("new session was not stored")
	}
}
