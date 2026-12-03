package logger

import "testing"

func TestNew(t *testing.T) {
	if _, err := New("no-such-level"); err == nil {
		t.Fatal("expected error")
	}
	log, err := New("info")
	if err != nil || log == nil {
		t.Fatalf("log = %v, err = %v", log, err)
	}
}
