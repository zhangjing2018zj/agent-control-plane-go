package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"
)

func TestClientInitializeListAndCallTool(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	go serveMCP(serverConn)

	client := NewClient(clientConn, clientConn, clientConn)
	if err := client.Initialize(context.Background(), "2025-06-18", "test", "1.0"); err != nil {
		t.Fatal(err)
	}
	tools, err := client.Tools(context.Background(), "mcp_")
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Definition().Function.Name != "mcp_echo" {
		t.Fatalf("tools = %+v", tools)
	}
	result, err := tools[0].Execute(context.Background(), json.RawMessage(`{"text":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	if result != "echo: hello" {
		t.Fatalf("result = %q", result)
	}
}

func serveMCP(conn net.Conn) {
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	defer writer.Flush()
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return
		}
		var request rpcRequest
		if json.Unmarshal(line, &request) != nil {
			continue
		}
		if request.ID == 0 {
			continue
		}
		var result any
		switch request.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-06-18",
				"serverInfo":      map[string]string{"name": "test", "version": "1"},
				"capabilities":    map[string]any{},
			}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name": "echo", "description": "echo text",
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"text": map[string]any{"type": "string"}},
					"required":   []string{"text"},
				},
			}}}
		case "tools/call":
			result = map[string]any{"content": []map[string]string{{"type": "text", "text": "echo: hello"}}}
		default:
			result = map[string]any{}
		}
		response, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		_, _ = writer.Write(append(response, '\n'))
		_ = writer.Flush()
	}
}
