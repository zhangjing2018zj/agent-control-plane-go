package callback

import (
	"context"
	"testing"
)

func TestDispatcher(t *testing.T) {
	count := 0
	dispatcher := NewDispatcher(HandlerFunc(func(_ context.Context, event Event) {
		if event.Name == "agent.start" && !event.Timestamp.IsZero() {
			count++
		}
	}))
	dispatcher.Emit(context.Background(), Event{Name: "agent.start"})
	if count != 1 {
		t.Fatalf("count = %d", count)
	}
}
