package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/devicetools"
	"github.com/stretchr/testify/require"
)

func candidate() devicetools.DiscoveryInput {
	return devicetools.DiscoveryInput{Fingerprint: strings.Repeat("a", 64), Name: "switch", Protocol: "SSDP", Address: "192.168.1.20", ServiceType: "upnp:rootdevice", TTLSeconds: 300}
}

func TestEndpointSafety(t *testing.T) {
	for _, endpoint := range []string{"https://api.example.test/graphql", "http://localhost:8080/graphql", "http://127.0.0.1:8080/graphql", "http://[::1]/graphql"} {
		require.NoError(t, validateEndpoint(endpoint))
	}
	for _, endpoint := range []string{"", "http://192.168.1.1/graphql", "file:///etc/passwd", "https://user:pass@api.example.test/graphql", "https://api.example.test/graphql#fragment", "https://api.example.test/graphql?token=secret"} {
		require.Error(t, validateEndpoint(endpoint))
	}
}

func TestSubmissionAuthenticatesAndUsesWorkspace(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "Bearer test.jwt", r.Header.Get("Authorization"))
		require.Equal(t, "11111111-1111-4111-8111-111111111111", r.Header.Get("X-Workspace-ID"))
		var payload struct {
			Query     string `json:"query"`
			Variables struct {
				Inputs []devicetools.DiscoveryInput `json:"inputs"`
			} `json:"variables"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		require.Contains(t, payload.Query, "reportDiscoveredDevices")
		require.Len(t, payload.Variables.Inputs, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"reportDiscoveredDevices":[{"id":"candidate-id"}]}}`)
	}))
	defer server.Close()
	count, err := submit(context.Background(), server.URL, "11111111-1111-4111-8111-111111111111", "test.jwt", []devicetools.DiscoveryInput{candidate()})
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.True(t, called)
}

func TestSubmissionDoesNotFollowRedirects(t *testing.T) {
	redirected := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected = true }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, err := submit(context.Background(), server.URL, "workspace", "jwt", []devicetools.DiscoveryInput{candidate()})
	require.Error(t, err)
	require.False(t, redirected)
}

func TestGraphQLRejectionAndResponseBounds(t *testing.T) {
	for _, response := range []string{`{"errors":[{"message":"forbidden"}]}`, `{"data":{}}`, strings.Repeat("x", 1048577)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, response) }))
		_, err := submit(context.Background(), server.URL, "workspace", "jwt", []devicetools.DiscoveryInput{candidate()})
		require.Error(t, err)
		server.Close()
	}
}

func TestInvalidArgumentsFailBeforeAnyNetwork(t *testing.T) {
	for _, args := range [][]string{{}, {"--interface", "en0", "--timeout", "0s", "--dry-run"}, {"--interface", "en0", "--timeout", "31s", "--dry-run"}, {"--interface", "en0", "--graphql", "http://192.168.1.1", "--workspace", "invalid"}} {
		require.Error(t, run(context.Background(), args, io.Discard))
	}
}
