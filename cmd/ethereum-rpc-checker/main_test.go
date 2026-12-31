package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestOnce(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"result":"0x10"}`)
	}))
	defer good.Close()
	bad := httptest.NewServer(http.NotFoundHandler())
	defer bad.Close()

	tests := map[string]struct {
		urls []string
		code int
	}{
		"all healthy":   {[]string{good.URL, good.URL}, exitOK},
		"one unhealthy": {[]string{bad.URL, good.URL}, exitUnhealthy},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			yaml := "endpoints:\n"
			for i, u := range tt.urls {
				yaml += fmt.Sprintf("  - {name: node%d, url: %q}\n", i, u)
			}
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
				t.Fatal(err)
			}

			var out bytes.Buffer
			if code := run(path, false, true, &out); code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
			var report struct {
				Healthy   bool
				Method    string
				Endpoints []struct {
					Endpoint    string
					Healthy     bool
					BlockNumber *uint64 `json:"block_number"`
					Error       string
				}
			}
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatalf("stdout is not pure JSON: %v\n%s", err, out.String())
			}
			if report.Healthy != (tt.code == exitOK) || report.Method != "eth_blockNumber" || len(report.Endpoints) != 2 {
				t.Fatalf("unexpected report: %s", out.String())
			}
			for i, e := range report.Endpoints {
				healthy := tt.urls[i] == good.URL
				if e.Endpoint != fmt.Sprintf("node%d", i) || e.Healthy != healthy ||
					(e.BlockNumber != nil) != healthy || (e.Error == "") != healthy {
					t.Errorf("unexpected result: %+v", e)
				}
			}
		})
	}
}

func TestInvalidConfigExitCode(t *testing.T) {
	var out bytes.Buffer
	if code := run(filepath.Join(t.TempDir(), "missing.yaml"), false, true, &out); code != exitError {
		t.Errorf("exit code = %d, want %d", code, exitError)
	}
	if out.Len() != 0 {
		t.Errorf("unexpected stdout: %s", out.String())
	}
}
