package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestLogger(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		handler    http.HandlerFunc
		wantStatus int
		wantBytes  int
		wantLevel  string
	}{
		{
			name:   "implicit 200 OK",
			method: http.MethodGet,
			path:   "/health",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("ok"))
			},
			wantStatus: http.StatusOK,
			wantBytes:  2,
			wantLevel:  "INFO",
		},
		{
			name:   "explicit 404 logs WARN",
			method: http.MethodGet,
			path:   "/missing",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("not found"))
			},
			wantStatus: http.StatusNotFound,
			wantBytes:  9,
			wantLevel:  "WARN",
		},
		{
			name:   "explicit 500 logs ERROR",
			method: http.MethodPost,
			path:   "/boom",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus: http.StatusInternalServerError,
			wantBytes:  0,
			wantLevel:  "ERROR",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

			wrapped := RequestLogger(logger)(tc.handler)

			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			wrapped.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("response status = %d, want %d", rec.Code, tc.wantStatus)
			}

			var entry map[string]any
			if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
				t.Fatalf("failed to parse log JSON %q: %v", buf.String(), err)
			}

			if entry["level"] != tc.wantLevel {
				t.Errorf("log level = %v, want %s", entry["level"], tc.wantLevel)
			}
			if entry["method"] != tc.method {
				t.Errorf("log method = %v, want %s", entry["method"], tc.method)
			}
			if entry["path"] != tc.path {
				t.Errorf("log path = %v, want %s", entry["path"], tc.path)
			}
			if int(entry["status"].(float64)) != tc.wantStatus {
				t.Errorf("log status = %v, want %d", entry["status"], tc.wantStatus)
			}
			if int(entry["bytes"].(float64)) != tc.wantBytes {
				t.Errorf("log bytes = %v, want %d", entry["bytes"], tc.wantBytes)
			}
			if _, ok := entry["latency_ms"]; !ok {
				t.Errorf("expected latency_ms field in log entry")
			}
		})
	}
}
