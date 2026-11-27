// SPDX-License-Identifier: MPL-2.0

package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/StephanMeijer/whatsapp-mcp/internal/storetest"
)

func TestHandlerModernDiscovery(t *testing.T) {
	srv, err := New("test", &fakeWA{}, storetest.New(t), Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(Handler(srv, HandlerOptions{}))
	defer ts.Close()

	const version = "2026-07-28"
	for _, method := range []string{"server/discover", "tools/list"} {
		t.Run(method, func(t *testing.T) {
			body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"` + version + `","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
			req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("Mcp-Protocol-Version", version)
			req.Header.Set("Mcp-Method", method)
			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Mcp-Session-Id") != "" {
				t.Fatalf("expected a successful sessionless response: status %d, body %s", resp.StatusCode, raw)
			}
			payload := string(raw)
			if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
				for _, line := range strings.Split(payload, "\n") {
					if data, ok := strings.CutPrefix(line, "data:"); ok {
						payload = strings.TrimSpace(data)
						break
					}
				}
			}
			var envelope struct {
				Result struct {
					SupportedVersions []string                `json:"supportedVersions"`
					Tools             []struct{ Name string } `json:"tools"`
				}
			}
			if err := json.Unmarshal([]byte(payload), &envelope); err != nil {
				t.Fatal(err)
			}
			if method == "server/discover" && !slices.Contains(envelope.Result.SupportedVersions, version) {
				t.Fatalf("discovery did not advertise %s: %s", version, payload)
			}
			if method == "tools/list" && !slices.ContainsFunc(envelope.Result.Tools, func(tool struct{ Name string }) bool {
				return tool.Name == "list_messages"
			}) {
				t.Fatalf("tool listing did not include list_messages: %s", payload)
			}
		})
	}
}

// A reverse proxy on the same machine that keeps the client's Host (Caddy,
// Tailscale Serve) reaches a loopback listener with a public Host. The SDK
// refuses that as DNS rebinding unless the check is handed to the caller.
func TestHandlerBehindProxy(t *testing.T) {
	srv, err := New("test", &fakeWA{}, storetest.New(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	initialize := func(h http.Handler) int {
		ts := httptest.NewServer(h) // listens on loopback
		defer ts.Close()
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18",` +
			`"capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "wa.example.com"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	if got := initialize(Handler(srv, HandlerOptions{})); got != http.StatusForbidden {
		t.Errorf("default: status %d, want 403 from the SDK's Host check", got)
	}
	if got := initialize(Handler(srv, HandlerOptions{HostCheckedByCaller: true})); got != http.StatusOK {
		t.Errorf("host checked by caller: status %d, want 200", got)
	}
}
