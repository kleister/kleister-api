package authz

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	fgaSdk "github.com/openfga/go-sdk"
	fgaClient "github.com/openfga/go-sdk/client"
	"github.com/openfga/go-sdk/credentials"
	"github.com/openfga/language/pkg/go/transformer"

	"github.com/kleister/kleister-api/pkg/config"
)

// external implements Checker by talking to a standalone OpenFGA service over
// the official SDK, used for larger deployments that run OpenFGA on its own.
type external struct {
	client  *fgaClient.OpenFgaClient
	storeID string
	modelID string
}

var _ Checker = (*external)(nil)

func newExternal(cfg config.Authz) (Checker, error) {
	if cfg.API == "" {
		return nil, fmt.Errorf("authz: api is required for the external driver")
	}

	httpClient, err := externalHTTPClient(cfg)

	if err != nil {
		return nil, err
	}

	// The token is used as it is: secrets (file:// and base64://) are
	// resolved once, centrally, by config.ResolveSecrets.
	creds := &credentials.Credentials{
		Method: credentials.CredentialsMethodNone,
	}

	if cfg.Token != "" {
		creds = &credentials.Credentials{
			Method: credentials.CredentialsMethodApiToken,
			Config: &credentials.Config{
				ApiToken: cfg.Token,
			},
		}
	}

	client, err := fgaClient.NewSdkClient(&fgaClient.ClientConfiguration{
		ApiUrl:      cfg.API,
		StoreId:     cfg.Store,
		Credentials: creds,
		HTTPClient:  httpClient,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to create authz client: %w", err)
	}

	e := &external{
		client:  client,
		storeID: cfg.Store,
	}

	if err := e.bootstrap(context.Background()); err != nil {
		return nil, err
	}

	return e, nil
}

// externalHTTPClient builds the HTTP client of the external service from the
// TLS settings. It returns nil when TLS is not enabled, so the SDK default
// applies (which still verifies certificates of an https url). Settings that
// would be ignored without tls.enabled are refused, as is tls.enabled with a
// plain http url, instead of silently talking unencrypted.
func externalHTTPClient(cfg config.Authz) (*http.Client, error) {
	settings := cfg.TLS

	if !settings.Enabled {
		if settings.CA != "" || settings.Cert != "" || settings.Key != "" || settings.SkipVerify {
			return nil, fmt.Errorf("authz: tls settings require tls.enabled")
		}

		return nil, nil
	}

	if !strings.HasPrefix(strings.ToLower(cfg.API), "https://") {
		return nil, fmt.Errorf("authz: tls.enabled requires an https api url")
	}

	if (settings.Cert == "") != (settings.Key == "") {
		return nil, fmt.Errorf("authz: tls.cert and tls.key must be set together")
	}

	tlsConfig := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: settings.SkipVerify, //nolint:gosec // opt-in setting that is documented as being for tests only
	}

	if settings.CA != "" {
		bundle, err := os.ReadFile(settings.CA)

		if err != nil {
			return nil, fmt.Errorf("failed to read authz tls ca: %w", err)
		}

		pool := x509.NewCertPool()

		if !pool.AppendCertsFromPEM(bundle) {
			return nil, fmt.Errorf("failed to parse authz tls ca: no certificate found")
		}

		tlsConfig.RootCAs = pool
	}

	if settings.Cert != "" {
		pair, err := tls.LoadX509KeyPair(settings.Cert, settings.Key)

		if err != nil {
			return nil, fmt.Errorf("failed to load authz tls client certificate: %w", err)
		}

		tlsConfig.Certificates = []tls.Certificate{pair}
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig

	return &http.Client{
		Transport: transport,
	}, nil
}

// externalModel is the JSON form of a compiled authorization model, which is
// what the SDK talks and what the digest is computed over.
type externalModel struct {
	SchemaVersion   string                       `json:"schema_version"`
	TypeDefinitions []fgaSdk.TypeDefinition      `json:"type_definitions"`
	Conditions      *map[string]fgaSdk.Condition `json:"conditions,omitempty"`
}

func (e *external) bootstrap(ctx context.Context) error {
	if e.storeID == "" {
		storeID, err := e.resolveStore(ctx)

		if err != nil {
			return err
		}

		e.storeID = storeID
	}

	if err := e.client.SetStoreId(e.storeID); err != nil {
		return fmt.Errorf("failed to set authz store id: %w", err)
	}

	data, err := transformer.TransformDSLToJSON(modelDSL)

	if err != nil {
		return fmt.Errorf("failed to compile authorization model: %w", err)
	}

	var compiled externalModel

	if err := json.Unmarshal([]byte(data), &compiled); err != nil {
		return fmt.Errorf("failed to parse compiled authorization model: %w", err)
	}

	digest, err := canonicalDigest(compiled.SchemaVersion, compiled.TypeDefinitions, compiled.Conditions)

	if err != nil {
		return err
	}

	one := int32(1)

	// Only the newest model counts, see the embedded engine.
	existing, err := e.client.ReadAuthorizationModels(ctx).
		Options(fgaClient.ClientReadAuthorizationModelsOptions{
			PageSize: &one,
		}).
		Execute()

	if err != nil {
		return fmt.Errorf("failed to read authz models: %w", err)
	}

	if models := existing.GetAuthorizationModels(); len(models) > 0 {
		latest := models[0]
		latestDigest, err := canonicalDigest(latest.SchemaVersion, latest.TypeDefinitions, latest.Conditions)

		if err != nil {
			return err
		}

		if latestDigest == digest {
			e.modelID = latest.Id

			return e.client.SetAuthorizationModelId(e.modelID)
		}
	}

	written, err := e.client.WriteAuthorizationModel(ctx).
		Body(fgaClient.ClientWriteAuthorizationModelRequest{
			SchemaVersion:   compiled.SchemaVersion,
			TypeDefinitions: compiled.TypeDefinitions,
			Conditions:      compiled.Conditions,
		}).
		Execute()

	if err != nil {
		return fmt.Errorf("failed to write authz model: %w", err)
	}

	e.modelID = written.AuthorizationModelId

	if err := e.client.SetAuthorizationModelId(e.modelID); err != nil {
		return fmt.Errorf("failed to set authz model id: %w", err)
	}

	return nil
}

func canonicalDigest(schemaVersion string, typeDefinitions []fgaSdk.TypeDefinition, conditions *map[string]fgaSdk.Condition) (string, error) {
	data, err := json.Marshal(externalModel{
		SchemaVersion:   schemaVersion,
		TypeDefinitions: typeDefinitions,
		Conditions:      conditions,
	})

	if err != nil {
		return "", fmt.Errorf("failed to marshal authz model: %w", err)
	}

	sum := sha256.Sum256(data)

	return fmt.Sprintf("%x", sum[:]), nil
}

// resolveStore finds the store by its name, across all pages, and creates it
// when it does not exist yet, see the embedded engine.
func (e *external) resolveStore(ctx context.Context) (string, error) {
	name := storeName

	var token string

	for {
		opts := fgaClient.ClientListStoresOptions{
			Name: &name,
		}

		if token != "" {
			opts.ContinuationToken = &token
		}

		existing, err := e.client.ListStores(ctx).Options(opts).Execute()

		if err != nil {
			return "", fmt.Errorf("failed to list authz stores: %w", err)
		}

		for _, s := range existing.GetStores() {
			if s.Name == storeName {
				return s.Id, nil
			}
		}

		token = existing.GetContinuationToken()

		if token == "" {
			break
		}
	}

	created, err := e.client.CreateStore(ctx).
		Body(fgaClient.ClientCreateStoreRequest{
			Name: storeName,
		}).
		Execute()

	if err != nil {
		return "", fmt.Errorf("failed to create authz store: %w", err)
	}

	return created.Id, nil
}

func (e *external) Check(ctx context.Context, subject, relation, object string) (bool, error) {
	resp, err := e.client.Check(ctx).
		Body(fgaClient.ClientCheckRequest{
			User:     subject,
			Relation: relation,
			Object:   object,
		}).
		Options(fgaClient.ClientCheckOptions{
			StoreId:              &e.storeID,
			AuthorizationModelId: &e.modelID,
		}).
		Execute()

	if err != nil {
		return false, fmt.Errorf("failed to check authorization: %w", err)
	}

	return resp.GetAllowed(), nil
}

func (e *external) Write(ctx context.Context, tuples ...TupleKey) error {
	for _, batch := range batches(tuples) {
		writes := make([]fgaClient.ClientTupleKey, 0, len(batch))

		for _, t := range batch {
			writes = append(writes, fgaClient.ClientTupleKey{
				User:     t.Subject,
				Relation: t.Relation,
				Object:   t.Object,
			})
		}

		_, err := e.client.Write(ctx).
			Body(fgaClient.ClientWriteRequest{
				Writes: writes,
			}).
			Options(fgaClient.ClientWriteOptions{
				StoreId:              &e.storeID,
				AuthorizationModelId: &e.modelID,
				Conflict: fgaClient.ClientWriteConflictOptions{
					OnDuplicateWrites: fgaClient.CLIENT_WRITE_REQUEST_ON_DUPLICATE_WRITES_IGNORE,
				},
			}).
			Execute()

		if err != nil {
			return fmt.Errorf("failed to write authz tuples: %w", err)
		}
	}

	return nil
}

func (e *external) Delete(ctx context.Context, tuples ...TupleKey) error {
	for _, batch := range batches(tuples) {
		deletes := make([]fgaClient.ClientTupleKeyWithoutCondition, 0, len(batch))

		for _, t := range batch {
			deletes = append(deletes, fgaClient.ClientTupleKeyWithoutCondition{
				User:     t.Subject,
				Relation: t.Relation,
				Object:   t.Object,
			})
		}

		_, err := e.client.Write(ctx).
			Body(fgaClient.ClientWriteRequest{
				Deletes: deletes,
			}).
			Options(fgaClient.ClientWriteOptions{
				StoreId:              &e.storeID,
				AuthorizationModelId: &e.modelID,
				Conflict: fgaClient.ClientWriteConflictOptions{
					OnMissingDeletes: fgaClient.CLIENT_WRITE_REQUEST_ON_MISSING_DELETES_IGNORE,
				},
			}).
			Execute()

		if err != nil {
			return fmt.Errorf("failed to delete authz tuples: %w", err)
		}
	}

	return nil
}

func (e *external) Read(ctx context.Context, object string, relations ...string) ([]TupleKey, error) {
	return e.read(ctx, fgaClient.ClientReadRequest{Object: &object}, relations...)
}

func (e *external) ReadByUser(ctx context.Context, subject, objectType string, relations ...string) ([]TupleKey, error) {
	typeOnly := objectType + ":"

	return e.read(ctx, fgaClient.ClientReadRequest{Object: &typeOnly, User: &subject}, relations...)
}

func (e *external) ReadAll(ctx context.Context) ([]TupleKey, error) {
	return e.read(ctx, fgaClient.ClientReadRequest{})
}

// read pages through every tuple matching body, keeping only the given
// relations when any are provided.
func (e *external) read(ctx context.Context, body fgaClient.ClientReadRequest, relations ...string) ([]TupleKey, error) {
	wanted := make(map[string]bool, len(relations))

	for _, r := range relations {
		wanted[r] = true
	}

	results := make([]TupleKey, 0)

	var token string

	for {
		opts := fgaClient.ClientReadOptions{
			StoreId: &e.storeID,
		}

		if token != "" {
			opts.ContinuationToken = &token
		}

		resp, err := e.client.Read(ctx).
			Body(body).
			Options(opts).
			Execute()

		if err != nil {
			return nil, fmt.Errorf("failed to read authz tuples: %w", err)
		}

		for _, tuple := range resp.Tuples {
			key := tuple.Key

			if len(wanted) > 0 && !wanted[key.Relation] {
				continue
			}

			results = append(results, TupleKey{
				Object:    key.Object,
				Relation:  key.Relation,
				Subject:   key.User,
				CreatedAt: tuple.Timestamp,
			})
		}

		token = resp.ContinuationToken

		if token == "" {
			return results, nil
		}
	}
}

func (e *external) ListObjects(ctx context.Context, subject, relation, objectType string) ([]string, error) {
	resp, err := e.client.ListObjects(ctx).
		Body(fgaClient.ClientListObjectsRequest{
			User:     subject,
			Relation: relation,
			Type:     objectType,
		}).
		Options(fgaClient.ClientListObjectsOptions{
			StoreId:              &e.storeID,
			AuthorizationModelId: &e.modelID,
		}).
		Execute()

	if err != nil {
		return nil, fmt.Errorf("failed to list authz objects: %w", err)
	}

	return resp.Objects, nil
}

func (e *external) Ready(ctx context.Context) error {
	if _, err := e.client.ListStores(ctx).Options(fgaClient.ClientListStoresOptions{}).Execute(); err != nil {
		return fmt.Errorf("authz server is not ready: %w", err)
	}

	return nil
}

func (e *external) Close() error {
	return nil
}
