package authz

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedDSN(t *testing.T) {
	tests := []struct {
		name   string
		cfg    config.Authz
		engine string
		uri    string
		fail   bool
	}{
		{
			name:   "sqlite default name",
			cfg:    config.Authz{},
			engine: "sqlite",
			uri:    defaultAuthzName,
		},
		{
			name:   "sqlite with options",
			cfg:    config.Authz{Driver: "sqlite3", Name: "a.sqlite3", Options: map[string]string{"cache": "shared"}},
			engine: "sqlite",
			uri:    "a.sqlite3?cache=shared",
		},
		{
			name:   "mysql defaults",
			cfg:    config.Authz{Driver: "mariadb", Address: "db", Username: "u", Password: "p", Name: "authz"},
			engine: "mysql",
			uri:    "u:p@tcp(db:3306)/authz?charset=utf8&loc=Local&parseTime=True",
		},
		{
			name:   "mysql without password and with a port",
			cfg:    config.Authz{Driver: "mysql", Address: "db", Port: "3307", Username: "u", Name: "authz", Options: map[string]string{"charset": "utf8mb4"}},
			engine: "mysql",
			uri:    "u@tcp(db:3307)/authz?charset=utf8mb4&loc=Local&parseTime=True",
		},
		{
			name:   "postgres defaults",
			cfg:    config.Authz{Driver: "postgresql", Address: "db", Username: "u", Password: "p", Name: "authz"},
			engine: "postgres",
			uri:    "postgres://u:p@db:5432/authz?sslmode=disable",
		},
		{
			name:   "postgres keeps the given sslmode",
			cfg:    config.Authz{Driver: "postgres", Address: "db", Port: "5433", Name: "authz", Options: map[string]string{"sslmode": "require"}},
			engine: "postgres",
			uri:    "postgres://db:5433/authz?sslmode=require",
		},
		{
			name: "unknown driver",
			cfg:  config.Authz{Driver: "oracle"},
			fail: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine, uri, err := embeddedDSN(tt.cfg)

			if tt.fail {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.engine, engine)
			assert.Equal(t, tt.uri, uri)
		})
	}
}

func TestNewRefusesAnExternalBackendWithoutAPI(t *testing.T) {
	_, err := New(config.Authz{Mode: config.AuthzModeExternal})

	require.Error(t, err)
}

func TestLockMigrationOfSqliteIsFree(t *testing.T) {
	release, err := lockMigration(t.Context(), "sqlite", "a.sqlite3")
	require.NoError(t, err)

	release()
}

func TestUniqueTuplesAndBatches(t *testing.T) {
	tuple := TupleKey{Object: "a:1", Relation: "user", Subject: "user:1"}
	other := TupleKey{Object: "a:1", Relation: "user", Subject: "user:2"}

	assert.Equal(t, []TupleKey{tuple, other}, uniqueTuples([]TupleKey{tuple, other, tuple}))

	stamped := tuple
	stamped.CreatedAt = time.Now()

	assert.Len(t, uniqueTuples([]TupleKey{tuple, stamped}), 1, "the creation time is no part of a tuple")
	assert.Empty(t, batches(nil))

	many := make([]TupleKey, 0, 2*maxTuplesPerWrite+1)

	for i := range 2*maxTuplesPerWrite + 1 {
		many = append(many, TupleKey{Object: "a:1", Relation: "user", Subject: "user:" + string(rune('a'+i%26)) + string(rune('a'+i/26))})
	}

	parts := batches(many)

	require.Len(t, parts, 3)
	assert.Len(t, parts[0], maxTuplesPerWrite)
	assert.Len(t, parts[2], 1)
}

func TestModelDigest(t *testing.T) {
	model, err := compileModel()
	require.NoError(t, err)

	first, err := modelDigest(model)
	require.NoError(t, err)

	second, err := modelDigest(model)
	require.NoError(t, err)

	assert.Equal(t, first, second)

	model.SchemaVersion = "other"

	changed, err := modelDigest(model)
	require.NoError(t, err)

	assert.NotEqual(t, first, changed)
}

func TestExternalHTTPClient(t *testing.T) {
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	cert := filepath.Join(dir, "cert.pem")
	key := filepath.Join(dir, "key.pem")
	garbage := filepath.Join(dir, "garbage.pem")

	writeTestCertificate(t, ca, cert, key)
	require.NoError(t, os.WriteFile(garbage, []byte("garbage"), 0o600))

	tests := []struct {
		name string
		cfg  config.Authz
		want bool
		fail bool
	}{
		{name: "disabled uses the default client", cfg: config.Authz{API: "https://fga"}},
		{name: "settings without enabled are refused", cfg: config.Authz{API: "https://fga", TLS: config.TLS{CA: ca}}, fail: true},
		{name: "skip verify without enabled is refused", cfg: config.Authz{API: "https://fga", TLS: config.TLS{SkipVerify: true}}, fail: true},
		{name: "enabled with plain http is refused", cfg: config.Authz{API: "http://fga", TLS: config.TLS{Enabled: true}}, fail: true},
		{name: "cert without key is refused", cfg: config.Authz{API: "https://fga", TLS: config.TLS{Enabled: true, Cert: cert}}, fail: true},
		{name: "missing ca is refused", cfg: config.Authz{API: "https://fga", TLS: config.TLS{Enabled: true, CA: filepath.Join(dir, "none.pem")}}, fail: true},
		{name: "garbage ca is refused", cfg: config.Authz{API: "https://fga", TLS: config.TLS{Enabled: true, CA: garbage}}, fail: true},
		{name: "garbage client certificate is refused", cfg: config.Authz{API: "https://fga", TLS: config.TLS{Enabled: true, Cert: garbage, Key: garbage}}, fail: true},
		{name: "enabled", cfg: config.Authz{API: "https://fga", TLS: config.TLS{Enabled: true}}, want: true},
		{name: "ca and client certificate", cfg: config.Authz{API: "HTTPS://fga", TLS: config.TLS{Enabled: true, CA: ca, Cert: cert, Key: key}}, want: true},
		{name: "skip verify", cfg: config.Authz{API: "https://fga", TLS: config.TLS{Enabled: true, SkipVerify: true}}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := externalHTTPClient(tt.cfg)

			if tt.fail {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, client != nil)
		})
	}
}

// writeTestCertificate writes a self signed certificate as CA, certificate
// and key, which is enough for the files to parse.
func writeTestCertificate(t *testing.T, caPath, certPath, keyPath string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "authz-test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	require.NoError(t, os.WriteFile(caPath, certPEM, 0o600))
	require.NoError(t, os.WriteFile(certPath, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600))
}
