package chat

import (
	"fmt"
	"testing"
)

func TestBrokerRetainsOrderedFinishedStreamsBeforeRejectingActiveOnes(t *testing.T) {
	b := newBroker()
	first, ok := b.create("first")
	if !ok {
		t.Fatal("create first stream failed")
	}
	second, ok := b.create("second")
	if !ok {
		t.Fatal("create second stream failed")
	}
	second.finish()

	for i := 2; i < defaultMaxRetainedTurns; i++ {
		if _, ok := b.create(fmt.Sprintf("turn-%d", i)); !ok {
			t.Fatalf("create stream %d failed", i)
		}
	}
	if _, ok := b.create("new"); !ok {
		t.Fatal("broker rejected a new stream even though a finished stream was retained")
	}
	if b.get("first") != first {
		t.Fatal("oldest active stream was evicted")
	}
	if b.get("second") != nil {
		t.Fatal("finished stream was not evicted in insertion order")
	}
}

func TestTurnStreamReplayLogIsBoundedAndSignalsGap(t *testing.T) {
	s := newTurnStream()
	for range defaultEventBuffer + 2 {
		s.publish(EventToken, "token")
	}

	s.mu.Lock()
	logLen := len(s.log)
	s.mu.Unlock()
	if logLen > defaultEventBuffer {
		t.Fatalf("log length = %d, want <= %d", logLen, defaultEventBuffer)
	}

	events, cancel := s.subscribe(1)
	defer cancel()
	first := <-events
	if first.Kind != EventReplayGap {
		t.Fatalf("first replay event kind = %v, want replay gap", first.Kind)
	}
}

func TestCancelFinishedTurnReturnsFalse(t *testing.T) {
	s := newTurnStream()
	s.finish()
	if s.cancelGeneration() {
		t.Fatal("cancelGeneration returned true for a finished stream")
	}
}

func TestSlowSubscriberCanResumeFullReplay(t *testing.T) {
	stream := newTurnStream()
	ch, cancel := stream.subscribe(0)
	defer cancel()
	for range 900 {
		stream.publish(EventToken, "x")
	}
	stream.finish()
	var cursor int64
	for ev := range ch {
		cursor = ev.Seq
	}
	resumed, stop := stream.subscribe(cursor)
	defer stop()
	for ev := range resumed {
		if ev.Seq != cursor+1 || ev.Kind != EventToken {
			t.Fatalf("gap after %d: %+v", cursor, ev)
		}
		cursor = ev.Seq
	}
	if cursor != 900 {
		t.Fatal(cursor)
	}
}
