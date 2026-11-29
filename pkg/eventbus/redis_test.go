package eventbus

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestRedisStreams(t *testing.T) {
	server := miniredis.RunT(t)
	bus, err := NewRedisStreams(Config{Address: server.Addr(), MaxLen: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	events, streamErrors := bus.Subscribe(ctx, "run-1", 0)
	if err := bus.Publish(context.Background(), Event{
		RunID: "run-1", Sequence: 1, Type: "assistant_delta", DataJSON: `{"delta":"hello"}`,
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event.Sequence != 1 || event.Type != "assistant_delta" {
			t.Fatalf("event = %+v", event)
		}
	case err := <-streamErrors:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("timed out waiting for event")
	}
}
