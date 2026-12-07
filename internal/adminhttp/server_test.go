package adminhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dhruv-ub/gatekeeper/internal/apikey"
)

type memoryStore struct {
	keys map[string]apikey.Key
}

func newMemoryStore() *memoryStore {
	return &memoryStore{keys: make(map[string]apikey.Key)}
}

func (s *memoryStore) Create(_ context.Context, key apikey.Key) error {
	s.keys[key.ID] = key
	return nil
}

func (s *memoryStore) FindByID(_ context.Context, id string) (apikey.Key, error) {
	key, ok := s.keys[id]
	if !ok {
		return apikey.Key{}, apikey.ErrNotFound
	}
	return key, nil
}

func (s *memoryStore) Revoke(_ context.Context, id string) error {
	key, ok := s.keys[id]
	if !ok {
		return apikey.ErrNotFound
	}
	now := time.Now()
	key.RevokedAt = &now
	s.keys[id] = key
	return nil
}

func TestAdminAPIKeyLifecycle(t *testing.T) {
	store := newMemoryStore()
	service, err := apikey.NewService(store, []byte("a-test-hash-secret-with-at-least-32-bytes"))
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	handler, err := NewHandler(service, "a-test-admin-token-with-at-least-32-bytes", nil)
	if err != nil {
		t.Fatalf("NewHandler failed: %v", err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	request := func(method, path, body string, authorized bool) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest failed: %v", err)
		}
		if authorized {
			req.Header.Set("Authorization", "Bearer a-test-admin-token-with-at-least-32-bytes")
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		return resp
	}

	unauthorized := request(http.MethodPost, "/api/v1/keys", `{}`, false)
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized create status = %d, want 401", unauthorized.StatusCode)
	}
	_ = unauthorized.Body.Close()

	created := request(http.MethodPost, "/api/v1/keys", `{"name":"test key","limit":5,"window":"1m"}`, true)
	if created.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", created.StatusCode)
	}
	var response struct {
		ID     string `json:"id"`
		APIKey string `json:"api_key"`
		Policy struct {
			Limit int `json:"limit"`
		} `json:"policy"`
	}
	if err := json.NewDecoder(created.Body).Decode(&response); err != nil {
		_ = created.Body.Close()
		t.Fatalf("decode create response: %v", err)
	}
	_ = created.Body.Close()
	if response.ID == "" || response.APIKey == "" || response.Policy.Limit != 5 {
		t.Fatalf("unexpected create response: %+v", response)
	}
	if _, err := service.Authenticate(context.Background(), response.APIKey); err != nil {
		t.Fatalf("new API key did not authenticate: %v", err)
	}

	revoked := request(http.MethodDelete, "/api/v1/keys/"+response.ID, "", true)
	if revoked.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke status = %d, want 204", revoked.StatusCode)
	}
	_ = revoked.Body.Close()
	if _, err := service.Authenticate(context.Background(), response.APIKey); err == nil {
		t.Fatal("revoked API key still authenticated")
	}
}

func TestAdminAPIRejectsInvalidRequestAndUnknownFields(t *testing.T) {
	service, err := apikey.NewService(newMemoryStore(), []byte("a-test-hash-secret-with-at-least-32-bytes"))
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	handler, err := NewHandler(service, "a-test-admin-token-with-at-least-32-bytes", nil)
	if err != nil {
		t.Fatalf("NewHandler failed: %v", err)
	}

	for _, body := range []string{
		`{"name":"key","limit":0,"window":"1m"}`,
		`{"name":"key","limit":5,"window":"1m","unexpected":true}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/keys", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer a-test-admin-token-with-at-least-32-bytes")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestAdminHandlerRequiresStrongToken(t *testing.T) {
	service, err := apikey.NewService(newMemoryStore(), []byte("a-test-hash-secret-with-at-least-32-bytes"))
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	if _, err := NewHandler(service, "short", nil); err == nil {
		t.Fatal("NewHandler accepted a weak admin token")
	}
}
