package redis

import "testing"

func TestRateLimitKeyAndBuildKey(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		parts     []string
		want      string
		wantErr   bool
	}{
		{
			name:      "user 101",
			namespace: NamespaceRateLimit,
			parts:     []string{"user_101"},
			want:      "rate_limit:user_101",
		},
		{
			name:      "user 102",
			namespace: NamespaceRateLimit,
			parts:     []string{"user_102"},
			want:      "rate_limit:user_102",
		},
		{
			name:      "user 103",
			namespace: NamespaceRateLimit,
			parts:     []string{"user_103"},
			want:      "rate_limit:user_103",
		},
		{
			name:      "multi-part key with dot and dash",
			namespace: NamespaceRateLimit,
			parts:     []string{"api-v1", "192.168.1.10"},
			want:      "rate_limit:api-v1:192.168.1.10",
		},
		{
			name:      "rejects uppercase namespace",
			namespace: "RateLimit",
			parts:     []string{"user_101"},
			wantErr:   true,
		},
		{
			name:      "rejects empty parts",
			namespace: NamespaceRateLimit,
			parts:     nil,
			wantErr:   true,
		},
		{
			name:      "rejects whitespace in segment",
			namespace: NamespaceRateLimit,
			parts:     []string{"user 101"},
			wantErr:   true,
		},
		{
			name:      "rejects colon injection in segment",
			namespace: NamespaceRateLimit,
			parts:     []string{"user:101"},
			wantErr:   true,
		},
		{
			name:      "rejects CRLF injection in segment",
			namespace: NamespaceRateLimit,
			parts:     []string{"user_101\r\nFLUSHALL"},
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildKey(tc.namespace, tc.parts...)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	got, err := RateLimitKey("user_101")
	if err != nil || got != "rate_limit:user_101" {
		t.Fatalf("RateLimitKey(\"user_101\") = (%q, %v), want (\"rate_limit:user_101\", nil)", got, err)
	}
}

func TestValidateKey(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		wantErr bool
	}{
		{name: "valid rate limit key", key: "rate_limit:user_101"},
		{name: "valid multi segment key", key: "rate_limit:tenant_a:user_102"},
		{name: "empty key", key: "", wantErr: true},
		{name: "missing namespace separator", key: "user_101", wantErr: true},
		{name: "trailing colon empty segment", key: "rate_limit:", wantErr: true},
		{name: "space in key", key: "rate_limit:user 101", wantErr: true},
		{name: "invalid namespace char", key: "rate-limit:user_101", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateKey(tc.key)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for key %q, got nil", tc.key)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for key %q: %v", tc.key, err)
			}
		})
	}
}
