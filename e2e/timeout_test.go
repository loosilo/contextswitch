package e2e

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestCommandTimeoutKillsChildren(t *testing.T) {
	start := time.Now()
	// The background child holds the output pipe open after its shell exits.
	out, err := boundedOutput(exec.Command("sh", "-c", "echo waiting; sleep 30 & wait"), time.Second)
	if err == nil || !strings.Contains(err.Error(), "exceeded") || !strings.Contains(string(out), "waiting") {
		t.Fatalf("output %q, error %v", out, err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("timeout did not stop the shell and its children promptly")
	}
}

func TestFlociHealth(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer server.Close()
			err := flociHealth(server.URL, time.Second)
			if (err == nil) != (status == http.StatusOK) {
				t.Fatalf("HTTP %d: %v", status, err)
			}
		})
	}
	t.Run("stalled", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
		defer server.Close()
		start := time.Now()
		if err := flociHealth(server.URL, 100*time.Millisecond); err == nil {
			t.Fatal("stalled health check succeeded")
		}
		if time.Since(start) > time.Second {
			t.Fatal("health check did not time out promptly")
		}
	})
}

func TestSSOApprovalOpensDevicePage(t *testing.T) {
	approved := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/device" || r.URL.Query().Get("user_code") != "TEST-CODE" {
			http.Error(w, "invalid device link", http.StatusBadRequest)
			return
		}
		approved <- struct{}{}
	}))
	defer server.Close()
	out, err := boundedOutput(exec.Command("sh", "./approve-sso.sh", server.URL+"/device?user_code=TEST-CODE"), 3*time.Second)
	if err != nil {
		t.Fatalf("SSO approval: %v; output: %s", err, out)
	}
	select {
	case <-approved:
	default:
		t.Fatalf("SSO device page was never opened; output: %s", out)
	}
}
