package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"
)

func TestNew(t *testing.T) {
	tests := []struct {
		name    string
		mode    string
		jwksURL string
	}{
		{"none mode", "none", ""},
		{"jwt mode", "jwt", "https://example.com/.well-known/jwks.json"},
		{"oidc mode", "oidc", "https://idp.example.com/jwks"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := zap.NewNop()
			p := New(tt.mode, tt.jwksURL, logger)

			if p == nil {
				t.Fatal("New() returned nil")
			}
			if p.mode != tt.mode {
				t.Errorf("mode = %q, want %q", p.mode, tt.mode)
			}
			if p.jwksURL != tt.jwksURL {
				t.Errorf("jwksURL = %q, want %q", p.jwksURL, tt.jwksURL)
			}
			if p.jwksCache == nil {
				t.Error("jwksCache should be initialized")
			}
		})
	}
}

func TestMiddleware_NoneMode(t *testing.T) {
	logger := zap.NewNop()
	p := New("none", "", logger)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := ClaimsFromContext(r.Context())
		if claims.Subject != "anonymous" {
			t.Errorf("Subject = %q, want %q", claims.Subject, "anonymous")
		}
		if claims.Tenant != "default" {
			t.Errorf("Tenant = %q, want %q", claims.Tenant, "default")
		}
		if claims.Namespace != "default" {
			t.Errorf("Namespace = %q, want %q", claims.Namespace, "default")
		}
		w.WriteHeader(http.StatusOK)
	})

	middleware := p.Middleware(handler)
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	rec := httptest.NewRecorder()

	middleware.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Status code = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestMiddleware_NoCredentials(t *testing.T) {
	logger := zap.NewNop()
	p := New("jwt", "https://example.com/jwks", logger)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("Handler should not be called when auth fails")
	})

	middleware := p.Middleware(handler)
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	rec := httptest.NewRecorder()

	middleware.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("Status code = %d, want %d", rec.Code, http.StatusUnauthorized)
	}

	body := strings.TrimSpace(rec.Body.String())
	if body != `{"error":"unauthorized"}` {
		t.Errorf("Body = %q, want unauthorized error", body)
	}
}

func TestClaimsFromContext(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		want *Claims
	}{
		{
			name: "with claims",
			ctx: context.WithValue(context.Background(), claimsKey, &Claims{
				Subject:   "user123",
				Tenant:    "acme",
				Namespace: "production",
				Roles:     []string{"developer"},
			}),
			want: &Claims{
				Subject:   "user123",
				Tenant:    "acme",
				Namespace: "production",
				Roles:     []string{"developer"},
			},
		},
		{
			name: "without claims",
			ctx:  context.Background(),
			want: &Claims{
				Subject:   "anonymous",
				Tenant:    "default",
				Namespace: "default",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClaimsFromContext(tt.ctx)
			if got.Subject != tt.want.Subject {
				t.Errorf("Subject = %q, want %q", got.Subject, tt.want.Subject)
			}
			if got.Tenant != tt.want.Tenant {
				t.Errorf("Tenant = %q, want %q", got.Tenant, tt.want.Tenant)
			}
			if got.Namespace != tt.want.Namespace {
				t.Errorf("Namespace = %q, want %q", got.Namespace, tt.want.Namespace)
			}
		})
	}
}

func TestValidateAPIKey(t *testing.T) {
	logger := zap.NewNop()
	p := New("jwt", "", logger)

	// Note: Current implementation is a placeholder that always succeeds
	claims, err := p.validateAPIKey("test-api-key-12345")
	if err != nil {
		t.Errorf("validateAPIKey() unexpected error: %v", err)
	}

	if claims.Subject != "api-key-user" {
		t.Errorf("Subject = %q, want %q", claims.Subject, "api-key-user")
	}
	if claims.Tenant != "default" {
		t.Errorf("Tenant = %q, want %q", claims.Tenant, "default")
	}
}

func TestValidateJWT_InvalidToken(t *testing.T) {
	logger := zap.NewNop()
	p := New("jwt", "", logger)

	tests := []struct {
		name  string
		token string
	}{
		{"empty token", ""},
		{"invalid format", "not.a.jwt"},
		{"random string", "thisisnotajwt"},
		{"malformed", "xxx.yyy.zzz"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := p.validateJWT(tt.token)
			if err == nil {
				t.Error("validateJWT() expected error for invalid token, got nil")
			}
		})
	}
}

func TestValidateJWT_ValidStructure(t *testing.T) {
	// Create a test RSA key pair
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("Failed to generate RSA key: %v", err)
	}

	// Create a JWT token
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub":       "user123",
		"tenant":    "acme",
		"namespace": "production",
		"roles":     []interface{}{"admin", "developer"},
		"exp":       time.Now().Add(time.Hour).Unix(),
	})
	token.Header["kid"] = "test-key-1"

	tokenString, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatalf("Failed to sign token: %v", err)
	}

	// Setup provider with the public key
	logger := zap.NewNop()
	p := New("jwt", "", logger)
	p.mu.Lock()
	p.jwksCache["test-key-1"] = &privateKey.PublicKey
	p.jwksFetched = time.Now()
	p.mu.Unlock()

	claims, err := p.validateJWT(tokenString)
	if err != nil {
		t.Fatalf("validateJWT() unexpected error: %v", err)
	}

	if claims.Subject != "user123" {
		t.Errorf("Subject = %q, want %q", claims.Subject, "user123")
	}
	if claims.Tenant != "acme" {
		t.Errorf("Tenant = %q, want %q", claims.Tenant, "acme")
	}
	if claims.Namespace != "production" {
		t.Errorf("Namespace = %q, want %q", claims.Namespace, "production")
	}
	if len(claims.Roles) != 2 {
		t.Errorf("Roles length = %d, want 2", len(claims.Roles))
	}
}

func TestValidateJWT_ECDSA(t *testing.T) {
	// Create ECDSA key pair
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("Failed to generate ECDSA key: %v", err)
	}

	token := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"sub": "user456",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	token.Header["kid"] = "ecdsa-key-1"

	tokenString, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatalf("Failed to sign token: %v", err)
	}

	logger := zap.NewNop()
	p := New("jwt", "", logger)
	p.mu.Lock()
	p.jwksCache["ecdsa-key-1"] = &privateKey.PublicKey
	p.jwksFetched = time.Now()
	p.mu.Unlock()

	claims, err := p.validateJWT(tokenString)
	if err != nil {
		t.Fatalf("validateJWT() with ECDSA unexpected error: %v", err)
	}

	if claims.Subject != "user456" {
		t.Errorf("Subject = %q, want %q", claims.Subject, "user456")
	}
}

func TestGetKey_CacheHit(t *testing.T) {
	logger := zap.NewNop()
	p := New("jwt", "", logger)

	// Populate cache
	testKey := &rsa.PublicKey{}
	p.mu.Lock()
	p.jwksCache["cached-key"] = testKey
	p.jwksFetched = time.Now()
	p.mu.Unlock()

	key, err := p.getKey("cached-key")
	if err != nil {
		t.Errorf("getKey() unexpected error: %v", err)
	}
	if key != testKey {
		t.Error("getKey() did not return cached key")
	}
}

func TestGetKey_CacheMiss(t *testing.T) {
	logger := zap.NewNop()
	p := New("jwt", "", logger)

	_, err := p.getKey("nonexistent-key")
	if err == nil {
		t.Error("getKey() expected error for missing key and no JWKS URL")
	}
}

func TestRefreshJWKS(t *testing.T) {
	// Create test JWKS server
	jwks := map[string]interface{}{
		"keys": []map[string]interface{}{
			{
				"kid": "test-key-1",
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
			},
			{
				"kid": "test-key-2",
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(jwks); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	logger := zap.NewNop()
	p := New("jwt", server.URL, logger)

	err := p.refreshJWKS()
	if err != nil {
		t.Fatalf("refreshJWKS() unexpected error: %v", err)
	}

	// Verify keys were cached
	p.mu.RLock()
	defer p.mu.RUnlock()

	if len(p.jwksCache) != 2 {
		t.Errorf("jwksCache length = %d, want 2", len(p.jwksCache))
	}

	if _, ok := p.jwksCache["test-key-1"]; !ok {
		t.Error("test-key-1 not found in cache")
	}
	if _, ok := p.jwksCache["test-key-2"]; !ok {
		t.Error("test-key-2 not found in cache")
	}
}

func TestRefreshJWKS_NoURL(t *testing.T) {
	logger := zap.NewNop()
	p := New("jwt", "", logger)

	err := p.refreshJWKS()
	if err == nil {
		t.Error("refreshJWKS() expected error when jwksURL is empty")
	}
}

func TestRefreshJWKS_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	logger := zap.NewNop()
	p := New("jwt", server.URL, logger)

	err := p.refreshJWKS()
	if err == nil {
		t.Error("refreshJWKS() expected error on server error")
	}
}

func TestRequireRole(t *testing.T) {
	tests := []struct {
		name           string
		requiredRole   string
		userRoles      []string
		expectAccess   bool
		expectedStatus int
	}{
		{
			name:           "has exact role",
			requiredRole:   "developer",
			userRoles:      []string{"developer"},
			expectAccess:   true,
			expectedStatus: http.StatusOK,
		},
		{
			name:           "has admin role",
			requiredRole:   "developer",
			userRoles:      []string{"admin"},
			expectAccess:   true,
			expectedStatus: http.StatusOK,
		},
		{
			name:           "missing role",
			requiredRole:   "admin",
			userRoles:      []string{"developer", "viewer"},
			expectAccess:   false,
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "no roles",
			requiredRole:   "admin",
			userRoles:      []string{},
			expectAccess:   false,
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "multiple roles with match",
			requiredRole:   "editor",
			userRoles:      []string{"viewer", "editor", "developer"},
			expectAccess:   true,
			expectedStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			})

			middleware := RequireRole(tt.requiredRole)(handler)

			ctx := context.WithValue(context.Background(), claimsKey, &Claims{
				Subject: "testuser",
				Roles:   tt.userRoles,
			})

			req := httptest.NewRequest(http.MethodGet, "/test", nil).WithContext(ctx)
			rec := httptest.NewRecorder()

			middleware.ServeHTTP(rec, req)

			if rec.Code != tt.expectedStatus {
				t.Errorf("Status code = %d, want %d", rec.Code, tt.expectedStatus)
			}
		})
	}
}

func TestMiddleware_APIKey(t *testing.T) {
	logger := zap.NewNop()
	p := New("jwt", "", logger)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := ClaimsFromContext(r.Context())
		if claims.Subject != "api-key-user" {
			t.Errorf("Subject = %q, want %q", claims.Subject, "api-key-user")
		}
		w.WriteHeader(http.StatusOK)
	})

	middleware := p.Middleware(handler)
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-API-Key", "test-key-12345")
	rec := httptest.NewRecorder()

	middleware.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Status code = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestClaims_NamespaceDefaulting(t *testing.T) {
	// Create a JWT without namespace field - should default to tenant
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("Failed to generate key: %v", err)
	}

	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub":    "user123",
		"tenant": "acme-corp",
		// namespace omitted intentionally
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	token.Header["kid"] = "test-key"

	tokenString, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatalf("Failed to sign token: %v", err)
	}

	logger := zap.NewNop()
	p := New("jwt", "", logger)
	p.mu.Lock()
	p.jwksCache["test-key"] = &privateKey.PublicKey
	p.jwksFetched = time.Now()
	p.mu.Unlock()

	claims, err := p.validateJWT(tokenString)
	if err != nil {
		t.Fatalf("validateJWT() error: %v", err)
	}

	if claims.Namespace != "acme-corp" {
		t.Errorf("Namespace = %q, want %q (should default to tenant)", claims.Namespace, "acme-corp")
	}
}
