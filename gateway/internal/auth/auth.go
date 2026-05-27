package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"
)

// Claims represents authenticated identity extracted from a JWT.
type Claims struct {
	Subject   string
	Tenant    string
	Namespace string
	Roles     []string
	Expiry    time.Time
}

type contextKey string

const claimsKey contextKey = "fn-auth-claims"

// Provider validates credentials and injects Claims into the request context.
type Provider struct {
	mode    string
	jwksURL string
	log     *zap.Logger

	mu         sync.RWMutex
	jwksCache  map[string]interface{} // kid → public key
	jwksFetched time.Time
}

// New returns an auth Provider.
func New(mode, jwksURL string, log *zap.Logger) *Provider {
	return &Provider{
		mode:      mode,
		jwksURL:   jwksURL,
		log:       log,
		jwksCache: make(map[string]interface{}),
	}
}

// Middleware returns an HTTP middleware that validates credentials.
func (p *Provider) Middleware(next http.Handler) http.Handler {
	if p.mode == "none" {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Inject anonymous identity so downstream code can always read claims
			ctx := context.WithValue(r.Context(), claimsKey, &Claims{
				Subject:   "anonymous",
				Tenant:    "default",
				Namespace: "default",
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, err := p.validate(r)
		if err != nil {
			p.log.Debug("auth failed", zap.Error(err), zap.String("path", r.URL.Path))
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), claimsKey, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ClaimsFromContext extracts Claims from context.
func ClaimsFromContext(ctx context.Context) *Claims {
	if c, ok := ctx.Value(claimsKey).(*Claims); ok {
		return c
	}
	return &Claims{Subject: "anonymous", Tenant: "default", Namespace: "default"}
}

func (p *Provider) validate(r *http.Request) (*Claims, error) {
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
		return p.validateJWT(tokenStr)
	}

	// API key fallback — X-API-Key header
	apiKey := r.Header.Get("X-API-Key")
	if apiKey != "" {
		return p.validateAPIKey(apiKey)
	}

	return nil, fmt.Errorf("no credentials provided")
}

func (p *Provider) validateJWT(tokenStr string) (*Claims, error) {
	// Parse without verifying first to get the kid
	unverified, _, err := jwt.NewParser().ParseUnverified(tokenStr, jwt.MapClaims{})
	if err != nil {
		return nil, fmt.Errorf("parsing token: %w", err)
	}

	kid, _ := unverified.Header["kid"].(string)
	key, err := p.getKey(kid)
	if err != nil {
		return nil, err
	}

	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodRSA); !ok {
			if _, ok := t.Method.(*jwt.SigningMethodECDSA); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
		}
		return key, nil
	})
	if err != nil || !token.Valid {
		return nil, fmt.Errorf("invalid token: %w", err)
	}

	mapClaims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, fmt.Errorf("invalid claims type")
	}

	sub, _ := mapClaims["sub"].(string)
	tenant, _ := mapClaims["tenant"].(string)
	namespace, _ := mapClaims["namespace"].(string)
	if namespace == "" {
		namespace = tenant
	}

	var roles []string
	if r, ok := mapClaims["roles"].([]interface{}); ok {
		for _, role := range r {
			if s, ok := role.(string); ok {
				roles = append(roles, s)
			}
		}
	}

	return &Claims{
		Subject:   sub,
		Tenant:    tenant,
		Namespace: namespace,
		Roles:     roles,
	}, nil
}

func (p *Provider) validateAPIKey(apiKey string) (*Claims, error) {
	// Hash the key and look it up — in production this would query a Kubernetes Secret
	hash := sha256.Sum256([]byte(apiKey))
	hashStr := hex.EncodeToString(hash[:])
	p.log.Debug("api key validation", zap.String("hash_prefix", hashStr[:8]))
	// Placeholder: real implementation queries k8s Secrets with label fn.kube-fn.io/api-key=<hash>
	return &Claims{
		Subject:   "api-key-user",
		Tenant:    "default",
		Namespace: "default",
	}, nil
}

func (p *Provider) getKey(kid string) (interface{}, error) {
	p.mu.RLock()
	key, found := p.jwksCache[kid]
	lastFetch := p.jwksFetched
	p.mu.RUnlock()

	if found && time.Since(lastFetch) < 5*time.Minute {
		return key, nil
	}

	if err := p.refreshJWKS(); err != nil {
		if found {
			return key, nil // Use stale cache
		}
		return nil, err
	}

	p.mu.RLock()
	key, found = p.jwksCache[kid]
	p.mu.RUnlock()

	if !found {
		return nil, fmt.Errorf("no key found for kid=%q", kid)
	}
	return key, nil
}

func (p *Provider) refreshJWKS() error {
	if p.jwksURL == "" {
		return fmt.Errorf("jwks-url not configured")
	}

	resp, err := http.Get(p.jwksURL)
	if err != nil {
		return fmt.Errorf("fetching JWKS: %w", err)
	}
	defer resp.Body.Close()

	var jwks struct {
		Keys []map[string]interface{} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&jwks); err != nil {
		return fmt.Errorf("decoding JWKS: %w", err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.jwksFetched = time.Now()
	// In production, properly parse RSA/EC keys from JWK format
	for _, key := range jwks.Keys {
		if kid, ok := key["kid"].(string); ok {
			p.jwksCache[kid] = key
		}
	}
	return nil
}

// RequireRole returns middleware that checks for a specific role.
func RequireRole(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := ClaimsFromContext(r.Context())
			for _, roleEntry := range claims.Roles {
				if roleEntry == role || roleEntry == "admin" {
					next.ServeHTTP(w, r)
					return
				}
			}
			http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
		})
	}
}
