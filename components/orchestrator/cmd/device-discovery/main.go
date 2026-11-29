// device-discovery is an explicit, bounded, local-LAN SSDP collector.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/devicetools"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("device-discovery", flag.ContinueOnError)
	iface := flags.String("interface", "", "Required local LAN interface (e.g. en0 or eth0)")
	timeout := flags.Duration("timeout", 5*time.Second, "Discovery time limit (1s..30s)")
	endpoint := flags.String("graphql", "", "GraphQL API endpoint (HTTPS, or loopback HTTP)")
	workspace := flags.String("workspace", "", "Required workspace UUID for submission")
	tokenFile := flags.String("token-file", "", "File containing user JWT; otherwise DEVICE_DISCOVERY_JWT env")
	dryRun := flags.Bool("dry-run", false, "Discover and print candidates without submitting")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	if *iface == "" {
		return fmt.Errorf("--interface is required; discovery never selects a network implicitly")
	}
	if *timeout < time.Second || *timeout > 30*time.Second {
		return fmt.Errorf("--timeout must be 1s..30s")
	}
	jwt := ""
	if !*dryRun {
		if err := validateEndpoint(*endpoint); err != nil {
			return err
		}
		if err := devicetools.ValidateID(*workspace); err != nil {
			return fmt.Errorf("--workspace: %w", err)
		}
		jwt = strings.TrimSpace(os.Getenv("DEVICE_DISCOVERY_JWT"))
		if *tokenFile != "" {
			file, err := os.Open(*tokenFile)
			if err != nil {
				return err
			}
			data, err := io.ReadAll(io.LimitReader(file, 65537))
			_ = file.Close()
			if err != nil {
				return err
			}
			if len(data) > 65536 {
				return fmt.Errorf("token file too large")
			}
			jwt = strings.TrimSpace(string(data))
		}
		if jwt == "" || len(jwt) > 65536 || strings.ContainsAny(jwt, "\r\n\t ") {
			return fmt.Errorf("provide a user JWT using --token-file or DEVICE_DISCOVERY_JWT")
		}
	}
	candidates, err := devicetools.CollectSSDP(ctx, *iface, *timeout)
	if err != nil {
		return err
	}
	if *dryRun {
		return json.NewEncoder(output).Encode(candidates)
	}
	if len(candidates) == 0 {
		_, err := fmt.Fprintln(output, "No SSDP candidates found; nothing submitted.")
		return err
	}
	count, err := submit(ctx, *endpoint, *workspace, jwt, candidates)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "Reported %d candidates. Review discoveries in the selected workspace; no devices were created.\n", count)
	return err
}

func validateEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return fmt.Errorf("--graphql must be a URL without credentials, query or fragment")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("--graphql must use HTTPS (HTTP allowed only on loopback)")
}

func submit(ctx context.Context, endpoint, workspace, jwt string, candidates []devicetools.DiscoveryInput) (int, error) {
	if err := validateEndpoint(endpoint); err != nil {
		return 0, err
	}
	if len(candidates) > devicetools.MaxDiscoveryBatch {
		return 0, fmt.Errorf("too many candidates")
	}
	for i := range candidates {
		if err := candidates[i].Validate(); err != nil {
			return 0, err
		}
	}
	payload, err := json.Marshal(map[string]any{
		"query":     `mutation ReportDiscoveredDevices($inputs: [DiscoveredDeviceInput!]!) { reportDiscoveredDevices(inputs: $inputs) { id } }`,
		"variables": map[string]any{"inputs": candidates},
	})
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+jwt)
	request.Header.Set("X-Workspace-ID", workspace)
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return 0, fmt.Errorf("candidate submission failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return 0, fmt.Errorf("candidate submission returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1048577))
	if err != nil {
		return 0, err
	}
	if len(data) > 1048576 {
		return 0, fmt.Errorf("GraphQL response exceeded 1 MiB")
	}
	var result struct {
		Data struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"reportDiscoveredDevices"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return 0, fmt.Errorf("invalid GraphQL response")
	}
	if len(result.Errors) > 0 {
		return 0, fmt.Errorf("GraphQL rejected discovery submission; check workspace membership and OPERATOR role")
	}
	if len(result.Data.Items) != len(candidates) {
		return 0, fmt.Errorf("GraphQL did not acknowledge all candidates")
	}
	return len(result.Data.Items), nil
}
