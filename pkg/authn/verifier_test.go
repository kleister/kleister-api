package authn

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"
)

// fakeIssuer is an OpenID Connect issuer that signs with keys it can rotate.
type fakeIssuer struct {
	t      *testing.T
	server *httptest.Server

	mu   sync.Mutex
	keys map[string]*rsa.PrivateKey
	hits int
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()

	f := &fakeIssuer{t: t, keys: map[string]*rsa.PrivateKey{}}
	f.addKey("one")

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.server.URL,
			"jwks_uri":                              f.server.URL + "/keys",
			"authorization_endpoint":                f.server.URL + "/auth",
			"token_endpoint":                        f.server.URL + "/token",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		f.hits++

		set := jose.JSONWebKeySet{}

		for id, key := range f.keys {
			set.Keys = append(set.Keys, jose.JSONWebKey{Key: &key.PublicKey, KeyID: id, Algorithm: "RS256", Use: "sig"})
		}

		_ = json.NewEncoder(w).Encode(set)
	})

	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)

	return f
}

func (f *fakeIssuer) addKey(id string) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(f.t, err)

	f.mu.Lock()
	f.keys[id] = key
	f.mu.Unlock()
}

func (f *fakeIssuer) dropKey(id string) {
	f.mu.Lock()
	delete(f.keys, id)
	f.mu.Unlock()
}

type override func(map[string]any)

func (f *fakeIssuer) token(kid string, mods ...override) string {
	f.t.Helper()

	f.mu.Lock()
	key := f.keys[kid]
	f.mu.Unlock()

	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", kid),
	)
	require.NoError(f.t, err)

	claims := map[string]any{
		"iss":                f.server.URL,
		"sub":                "user-1",
		"aud":                "web",
		"exp":                time.Now().Add(time.Hour).Unix(),
		"iat":                time.Now().Unix(),
		"email":              "Ada@Example.com",
		"email_verified":     true,
		"preferred_username": "ada",
		"name":               "Ada Lovelace",
		"groups":             []string{"ops", "dev"},
	}

	for _, mod := range mods {
		mod(claims)
	}

	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	require.NoError(f.t, err)

	return raw
}

func (f *fakeIssuer) verifier(opts ...func(*Options)) *Verifier {
	f.t.Helper()

	o := Options{Issuer: f.server.URL, Audiences: []string{"web"}, CacheTTL: -1}

	for _, opt := range opts {
		opt(&o)
	}

	v, err := NewVerifier(o)
	require.NoError(f.t, err)

	return v
}

func TestVerifierAcceptsAValidToken(t *testing.T) {
	f := newFakeIssuer(t)

	claims, err := f.verifier().Verify(context.Background(), f.token("one"))
	require.NoError(t, err)
	require.Equal(t, f.server.URL, claims.Issuer)
	require.Equal(t, "user-1", claims.Subject)
	require.Equal(t, "ada", claims.Username)
	require.Equal(t, "Ada Lovelace", claims.Name)
	require.Equal(t, "ada@example.com", claims.Email)
	require.True(t, claims.EmailVerified)
	require.Equal(t, []string{"ops", "dev"}, claims.Groups)
	require.True(t, claims.HasGroup("dev"))
}

func TestVerifierRefusesWhatIsWrong(t *testing.T) {
	f := newFakeIssuer(t)
	v := f.verifier()

	for name, raw := range map[string]string{
		"expired":        f.token("one", func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }),
		"not yet valid":  f.token("one", func(c map[string]any) { c["nbf"] = time.Now().Add(time.Hour).Unix() }),
		"wrong audience": f.token("one", func(c map[string]any) { c["aud"] = "other" }),
		"wrong issuer":   f.token("one", func(c map[string]any) { c["iss"] = "https://evil.example.com" }),
		"no subject":     f.token("one", func(c map[string]any) { delete(c, "sub") }),
		"garbage":        "not.a.jwt",
		"empty":          "",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := v.Verify(context.Background(), raw)
			require.Error(t, err)
			require.NotContains(t, err.Error(), raw+"x")
		})
	}
}

func TestVerifierToleratesASmallSkew(t *testing.T) {
	f := newFakeIssuer(t)
	raw := f.token("one", func(c map[string]any) { c["exp"] = time.Now().Add(-10 * time.Second).Unix() })

	_, err := f.verifier().Verify(context.Background(), raw)
	require.NoError(t, err, "within the default skew of 30 seconds")

	_, err = f.verifier(func(o *Options) { o.Skew = time.Second }).Verify(context.Background(), raw)
	require.Error(t, err)

	late := f.token("one", func(c map[string]any) { c["exp"] = time.Now().Add(-10 * time.Minute).Unix() })
	_, err = f.verifier(func(o *Options) { o.Skew = time.Hour }).Verify(context.Background(), late)
	require.Error(t, err, "the skew is bounded")
}

func TestVerifierRefusesUnsignedAndSymmetricTokens(t *testing.T) {
	f := newFakeIssuer(t)
	v := f.verifier()

	encode := func(v any) string {
		b, _ := json.Marshal(v)

		return base64.RawURLEncoding.EncodeToString(b)
	}

	claims := map[string]any{"iss": f.server.URL, "sub": "x", "aud": "web", "exp": time.Now().Add(time.Hour).Unix()}

	none := encode(map[string]any{"alg": "none", "typ": "JWT"}) + "." + encode(claims) + "."
	_, err := v.Verify(context.Background(), none)
	require.Error(t, err)

	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: []byte("0123456789abcdef0123456789abcdef")}, nil)
	require.NoError(t, err)

	hs, err := jwt.Signed(signer).Claims(claims).Serialize()
	require.NoError(t, err)

	_, err = v.Verify(context.Background(), hs)
	require.Error(t, err)

	_, err = NewVerifier(Options{Issuer: f.server.URL, Audiences: []string{"web"}, Algorithms: []string{"HS256"}})
	require.Error(t, err)
}

func TestVerifierRefreshesTheKeysOnAnUnknownKeyID(t *testing.T) {
	f := newFakeIssuer(t)
	v := f.verifier()

	_, err := v.Verify(context.Background(), f.token("one"))
	require.NoError(t, err)

	// The issuer rotates its keys, the new one is unknown to the cache.
	f.addKey("two")
	f.dropKey("one")

	_, err = v.Verify(context.Background(), f.token("two"))
	require.NoError(t, err)

	// A token of a key that is gone is refused.
	f.addKey("three")
	forged := f.token("three")
	f.dropKey("three")

	_, err = v.Verify(context.Background(), forged)
	require.Error(t, err)
}

func TestVerifierRetriesTheDiscoveryAfterAFailure(t *testing.T) {
	f := newFakeIssuer(t)
	now := time.Now()

	v := f.verifier(func(o *Options) {
		o.Client = &http.Client{Transport: failingTransport{}}
		o.Now = func() time.Time { return now }
	})

	_, err := v.Verify(context.Background(), f.token("one"))
	require.ErrorContains(t, err, "failed to discover")

	// Within the retry delay the failure is remembered.
	_, err = v.Verify(context.Background(), f.token("one"))
	require.ErrorContains(t, err, "failed to discover")

	v.opts.Client = nil
	now = now.Add(time.Minute)

	_, err = v.Verify(context.Background(), f.token("one", func(c map[string]any) { c["exp"] = now.Add(time.Hour).Unix() }))
	require.NoError(t, err)
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, http.ErrHandlerTimeout
}

func TestVerifierCachesAVerifiedToken(t *testing.T) {
	f := newFakeIssuer(t)
	now := time.Now()

	v := f.verifier(func(o *Options) {
		o.CacheTTL = 5 * time.Second
		o.Now = func() time.Time { return now }
	})

	raw := f.token("one")

	first, err := v.Verify(context.Background(), raw)
	require.NoError(t, err)

	f.dropKey("one")
	f.addKey("other")

	second, err := v.Verify(context.Background(), raw)
	require.NoError(t, err, "answered from the cache")
	require.Same(t, first, second)

	now = now.Add(6 * time.Second)

	_, ok := v.cache.Get(raw)
	require.False(t, ok, "the entry has run out")
}

func TestAuthenticatorPicksTheIssuer(t *testing.T) {
	a, b := newFakeIssuer(t), newFakeIssuer(t)

	auth, err := NewAuthenticator(a.verifier(), b.verifier(func(o *Options) { o.Connector = "second" }))
	require.NoError(t, err)
	require.Equal(t, []string{a.server.URL, b.server.URL}, auth.Issuers())

	claims, err := auth.Verify(context.Background(), b.token("one"))
	require.NoError(t, err)
	require.Equal(t, b.server.URL, claims.Issuer)
	require.Equal(t, "second", claims.Connector)

	_, err = auth.Verify(context.Background(), a.token("one", func(c map[string]any) { c["iss"] = "https://other.example.com" }))
	require.ErrorIs(t, err, ErrUnknownIssuer)

	_, err = auth.Verify(context.Background(), "opaque-token")
	require.ErrorIs(t, err, ErrInvalidToken)

	_, err = NewAuthenticator(a.verifier(), a.verifier())
	require.Error(t, err)
}

func TestMappingOfCustomClaims(t *testing.T) {
	f := newFakeIssuer(t)

	v := f.verifier(func(o *Options) {
		o.Mapping = Mapping{Username: "login", Groups: "roles", Email: "mail"}
	})

	claims, err := v.Verify(context.Background(), f.token("one", func(c map[string]any) {
		c["login"] = "lovelace"
		c["roles"] = []string{"admins"}
		c["mail"] = "a@b.c"
		c["federated_claims"] = map[string]any{"connector_id": "github"}
	}))
	require.NoError(t, err)
	require.Equal(t, "lovelace", claims.Username)
	require.Equal(t, []string{"admins"}, claims.Groups)
	require.Equal(t, "a@b.c", claims.Email)
	require.Equal(t, "github", claims.Connector)
}

func TestAdminsMatch(t *testing.T) {
	admins := Admins{
		{Subjects: []string{"root-sub"}, Emails: []string{"*@ops.example.com"}, Groups: []string{"platform"}},
		{Connector: "github", Usernames: []string{"octocat"}},
	}

	require.True(t, admins.Match(&Claims{Subject: "root-sub"}))
	require.True(t, admins.Match(&Claims{Email: "a@ops.example.com", EmailVerified: true}))
	require.False(t, admins.Match(&Claims{Email: "a@ops.example.com"}), "an unverified address counts for nothing")
	require.True(t, admins.Match(&Claims{Groups: []string{"x", "platform"}}))
	require.True(t, admins.Match(&Claims{Username: "octocat", Connector: "github"}))
	require.False(t, admins.Match(&Claims{Username: "octocat", Connector: "gitlab"}))
	require.False(t, admins.Match(&Claims{Subject: "someone", Username: "octocat"}))
}
