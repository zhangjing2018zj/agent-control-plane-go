package llm

import (
	"context"
	"testing"
)

type fixedClient string

func (c fixedClient) Chat(context.Context, ChatRequest) (ChatResponse, error) {
	return ChatResponse{
		Model:   string(c),
		Message: Message{Role: "assistant", Content: string(c)},
	}, nil
}

func TestMultiClientDispatchesByModel(t *testing.T) {
	client := NewMultiClient()
	if err := client.Register("model-a", fixedClient("a")); err != nil {
		t.Fatal(err)
	}
	if err := client.Register("model-b", fixedClient("b")); err != nil {
		t.Fatal(err)
	}
	response, err := client.Chat(context.Background(), ChatRequest{Model: "model-b"})
	if err != nil {
		t.Fatal(err)
	}
	if response.Message.Content != "b" {
		t.Fatalf("response = %+v", response)
	}
	if len(client.Models()) != 2 {
		t.Fatalf("models = %v", client.Models())
	}
}

func TestMultiClientRejectsUnknownAndDuplicateModel(t *testing.T) {
	client := NewMultiClient()
	if err := client.Register("model-a", fixedClient("a")); err != nil {
		t.Fatal(err)
	}
	if err := client.Register("model-a", fixedClient("a")); err == nil {
		t.Fatal("expected duplicate registration error")
	}
	if _, err := client.Chat(context.Background(), ChatRequest{Model: "missing"}); err == nil {
		t.Fatal("expected unknown model error")
	}
}
