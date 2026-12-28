package authn

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

var (
	// ErrUnknownIssuer is returned for a token of an issuer that is not configured.
	ErrUnknownIssuer = errors.New("unknown token issuer")

	// ErrInvalidToken is returned for a token that failed the verification.
	ErrInvalidToken = errors.New("invalid token")
)

// DefaultAlgorithms is the allow-list of signature algorithms. Symmetric
// algorithms and none are never accepted.
var DefaultAlgorithms = []string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512", "PS256", "PS384", "PS512", "EdDSA"}

const (
	// MaxSkew is the longest clock skew an issuer may be granted.
	MaxSkew = 2 * time.Minute

	defaultSkew     = 30 * time.Second
	defaultCacheTTL = 5 * time.Second
	retryDiscovery  = 5 * time.Second
)

// Options configures the verification of the tokens of one issuer.
type Options struct {
	// Issuer URL, its discovery document gives the keys.
	Issuer string
	// Audiences are the client ids a token may be issued for, the aud claim
	// has to contain one of them.
	Audiences []string
	// Algorithms allowed for the signature, DefaultAlgorithms when empty.
	Algorithms []string
	// Skew tolerated for exp and nbf, 30 seconds by default, at most MaxSkew.
	Skew time.Duration
	// CacheTTL is how long a verified token is remembered, a few seconds by
	// default. A negative value switches the cache off.
	CacheTTL time.Duration
	// Mapping of the claims to the attributes of a user.
	Mapping Mapping
	// Name of the upstream login of a provider, used when the token carries none.
	Connector string
	// Client for discovery and keys, http.DefaultClient when nil.
	Client *http.Client
	// Now returns the time, time.Now when nil.
	Now func() time.Time
}

// Verifier verifies the tokens of one OpenID Connect issuer, ID tokens and
// JWT access tokens alike. The discovery document is fetched on first use and
// again after a failure, the keys are refreshed when a token names an unknown
// key id.
type Verifier struct {
	opts  Options
	cache *Cache[*Claims]

	mu       sync.Mutex
	verifier *oidc.IDTokenVerifier
	failed   time.Time
	lastErr  error
}

// NewVerifier validates the options. It does not contact the issuer, which
// may be this very process and not listening yet.
func NewVerifier(opts Options) (*Verifier, error) {
	if opts.Issuer == "" {
		return nil, errors.New("the issuer of a verifier is required")
	}

	if len(opts.Audiences) == 0 {
		return nil, errors.New("a verifier needs at least one audience")
	}

	if len(opts.Algorithms) == 0 {
		opts.Algorithms = DefaultAlgorithms
	}

	for _, alg := range opts.Algorithms {
		if strings.EqualFold(alg, "none") || strings.HasPrefix(strings.ToUpper(alg), "HS") {
			return nil, fmt.Errorf("the algorithm %s cannot be allowed", alg)
		}
	}

	if opts.Skew <= 0 {
		opts.Skew = defaultSkew
	}

	opts.Skew = min(opts.Skew, MaxSkew)

	if opts.CacheTTL == 0 {
		opts.CacheTTL = defaultCacheTTL
	}

	if opts.Now == nil {
		opts.Now = time.Now
	}

	opts.Mapping = opts.Mapping.withDefaults()

	v := &Verifier{opts: opts}

	if opts.CacheTTL > 0 {
		v.cache = NewCache[*Claims](opts.CacheTTL, opts.Now)
	}

	return v, nil
}

// Issuer returns the issuer URL the verifier accepts.
func (v *Verifier) Issuer() string {
	return v.opts.Issuer
}

func (v *Verifier) discover(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.verifier != nil {
		return v.verifier, nil
	}

	if v.lastErr != nil && v.opts.Now().Sub(v.failed) < retryDiscovery {
		return nil, v.lastErr
	}

	// The keys outlive the request that found them.
	background := context.Background()

	if v.opts.Client != nil {
		background = oidc.ClientContext(background, v.opts.Client)
	}

	provider, err := oidc.NewProvider(background, v.opts.Issuer)

	if err != nil {
		v.failed = v.opts.Now()
		v.lastErr = fmt.Errorf("failed to discover the issuer: %w", err)

		return nil, v.lastErr
	}

	skew := v.opts.Skew
	now := v.opts.Now

	v.verifier = provider.VerifierContext(background, &oidc.Config{
		SkipClientIDCheck:    true,
		SupportedSigningAlgs: v.opts.Algorithms,
		// A token that expired within the skew still counts as valid.
		Now: func() time.Time { return now().Add(-skew) },
	})

	return v.verifier, nil
}

// Verify checks the signature, issuer, audience and lifetime of a token and
// returns its claims. The token is never part of an error.
func (v *Verifier) Verify(ctx context.Context, raw string) (*Claims, error) {
	if v.cache != nil {
		if claims, ok := v.cache.Get(raw); ok {
			return claims, nil
		}
	}

	verifier, err := v.discover(ctx)

	if err != nil {
		return nil, err
	}

	if v.opts.Client != nil {
		ctx = oidc.ClientContext(ctx, v.opts.Client)
	}

	token, err := verifier.Verify(ctx, raw)

	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidToken, sanitize(err, raw))
	}

	if !audienceAllowed(token.Audience, v.opts.Audiences) {
		return nil, fmt.Errorf("%w: the audience is not accepted", ErrInvalidToken)
	}

	// A skewed clock may let a token pass that nbf or iat put in the future.
	if token.Expiry.IsZero() || token.Subject == "" {
		return nil, fmt.Errorf("%w: exp and sub are required", ErrInvalidToken)
	}

	var all map[string]any

	if err := token.Claims(&all); err != nil {
		return nil, fmt.Errorf("%w: the claims are unreadable", ErrInvalidToken)
	}

	mapping := v.opts.Mapping

	claims := &Claims{
		Issuer:        token.Issuer,
		Subject:       token.Subject,
		Username:      stringClaim(all, mapping.Username),
		Name:          stringClaim(all, mapping.Name),
		Email:         strings.ToLower(stringClaim(all, mapping.Email)),
		EmailVerified: boolClaim(all, "email_verified"),
		Groups:        listClaim(all, mapping.Groups),
		Connector:     v.opts.Connector,
		Expiry:        token.Expiry.Unix(),
	}

	if federated, ok := all["federated_claims"].(map[string]any); ok {
		if id := stringClaim(federated, "connector_id"); id != "" {
			claims.Connector = id
		}
	}

	if v.cache != nil {
		v.cache.Set(raw, claims, token.Expiry)
	}

	return claims, nil
}

func audienceAllowed(got, allowed []string) bool {
	for _, aud := range got {
		for _, want := range allowed {
			if aud == want {
				return true
			}
		}
	}

	return false
}

// sanitize keeps the token out of an error message.
func sanitize(err error, raw string) string {
	return strings.ReplaceAll(err.Error(), raw, "[token]")
}

// IssuerOf reads the iss claim of a JWT without verifying anything, only to pick
// the verifier that will.
func IssuerOf(raw string) (string, bool) {
	parts := strings.Split(raw, ".")

	if len(parts) != 3 {
		return "", false
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])

	if err != nil {
		return "", false
	}

	var body struct {
		Issuer string `json:"iss"`
	}

	if err := json.Unmarshal(payload, &body); err != nil || body.Issuer == "" {
		return "", false
	}

	return body.Issuer, true
}
