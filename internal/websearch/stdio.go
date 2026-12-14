package websearch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// ServeStdio bridges MCP JSON-RPC messages over stdin/stdout to the local Clowder
// server's /api/v1/web-search/mcp endpoint.
func ServeStdio(in io.Reader, out io.Writer, baseURL string) error {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "http://127.0.0.1:3030"
	}
	endpoint := base + "/api/v1/web-search/mcp"
	client := &http.Client{Timeout: 45 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	reader := bufio.NewReaderSize(in, 64*1024)
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		line, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			if werr := relayLine(ctx, client, endpoint, trimmed, out); werr != nil {
				return werr
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func relayLine(ctx context.Context, client *http.Client, endpoint string, line []byte, out io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(line))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		var rpc rpcRequest
		if json.Unmarshal(line, &rpc) == nil && len(rpc.ID) > 0 && string(rpc.ID) != "null" {
			errResp := rpcResponse{
				JSONRPC: "2.0",
				ID:      rpc.ID,
				Error:   &rpcError{Code: -32000, Message: fmt.Sprintf("Cannot reach Clowder server (%s): %v", endpoint, err)},
			}
			b, _ := json.Marshal(errResp)
			_, werr := fmt.Fprintf(out, "%s\n", b)
			return werr
		}
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil
	}
	_, err = fmt.Fprintf(out, "%s\n", body)
	return err
}
