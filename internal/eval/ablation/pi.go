package ablation

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"time"
)

func startPi(ctx context.Context, node, entry, mcpURL, secret string) (string, *http.Client, func(), error) {
	if info, err := os.Stat(entry); err != nil || !info.Mode().IsRegular() {
		return "", nil, nil, fmt.Errorf("built Pi Fixture entry is unavailable")
	}
	client := &http.Client{
		Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext},
		Timeout:       31 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for attempt := 1; attempt <= 3 && ctx.Err() == nil; attempt++ {
		reserve, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return "", nil, nil, err
		}
		address := reserve.Addr().String()
		port := strconv.Itoa(reserve.Addr().(*net.TCPAddr).Port)
		if err := reserve.Close(); err != nil {
			return "", nil, nil, err
		}
		base := "http://" + address
		process := exec.CommandContext(ctx, node, entry)
		process.Env = []string{
			"AGENT_RUNTIME_HOST=127.0.0.1", "AGENT_RUNTIME_PORT=" + port, "INTERNAL_SHARED_SECRET=" + secret,
			"MCP_ENDPOINT=" + mcpURL, "AGENT_RUN_TIMEOUT_MS=30000", "AGENT_MAX_REQUEST_BYTES=65536",
		}
		process.Stdout, process.Stderr = io.Discard, io.Discard
		if err := process.Start(); err != nil {
			return "", nil, nil, fmt.Errorf("start Pi Fixture: %w", err)
		}
		done := make(chan struct{})
		go func() { defer close(done); _ = process.Wait() }()
		stop := func() {
			_ = process.Process.Kill()
			<-done
			client.CloseIdleConnections()
		}
		if piReady(ctx, client, base, secret, done) {
			return base, client, stop, nil
		}
		stop()
	}
	return "", nil, nil, fmt.Errorf("Pi Fixture did not pass authenticated readiness on a dedicated loopback port")
}

func piReady(ctx context.Context, client *http.Client, base, secret string, done <-chan struct{}) bool {
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-wait.Done():
			return false
		case <-done:
			return false
		case <-ticker.C:
			request, _ := http.NewRequestWithContext(wait, http.MethodGet, base+"/readyz", nil)
			request.Header.Set("X-Internal-Shared-Secret", secret)
			if response, err := client.Do(request); err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 8192))
				_ = response.Body.Close()
				if response.StatusCode == http.StatusOK {
					return true
				}
			}
		}
	}
}
