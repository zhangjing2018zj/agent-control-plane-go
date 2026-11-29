package chain

import (
	"context"
	"fmt"
	"testing"
)

func TestSequence(t *testing.T) {
	sequence := Sequence[int, int, string]{
		First: Func[int, int](func(_ context.Context, value int) (int, error) {
			return value * 2, nil
		}),
		Second: Func[int, string](func(_ context.Context, value int) (string, error) {
			return fmt.Sprintf("result=%d", value), nil
		}),
	}
	result, err := sequence.Invoke(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if result != "result=10" {
		t.Fatalf("result = %q", result)
	}
}
