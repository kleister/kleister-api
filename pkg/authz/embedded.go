package authz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/kleister/kleister-api/pkg/config"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/server"
	serverconfig "github.com/openfga/openfga/pkg/server/config"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/migrate"
	"github.com/openfga/openfga/pkg/storage/mysql"
	"github.com/openfga/openfga/pkg/storage/postgres"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
	"github.com/openfga/openfga/pkg/storage/sqlite"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// defaultAuthzName is used when no name is configured for the embedded
// sqlite3 driver.
const defaultAuthzName = "authz.sqlite3"

// embeddedDSN builds the connection string and the engine name expected by
// OpenFGA's migrate/storage packages ("sqlite", "mysql" or "postgres") from
// the same shape of fields config.Database uses (driver/address/port/
// username/password/name/options), rather than a single DSN string.
//
// The credentials are used as they are: secrets (file:// and base64://) are
// resolved once, centrally, by config.ResolveSecrets before a Checker is built.
func embeddedDSN(cfg config.Authz) (engine, uri string, err error) {
	switch cfg.Driver {
	case "", "sqlite", "sqlite3":
		name := cfg.Name

		if name == "" {
			name = defaultAuthzName
		}

		if len(cfg.Options) == 0 {
			return "sqlite", name, nil
		}

		meta := url.Values{}

		for key, val := range cfg.Options {
			meta.Set(key, val)
		}

		return "sqlite", fmt.Sprintf("%s?%s", name, meta.Encode()), nil

	case "mysql", "mariadb":
		username, password := cfg.Username, cfg.Password

		port := cfg.Port

		if port == "" {
			port = "3306"
		}

		meta := url.Values{}

		for key, val := range cfg.Options {
			meta.Set(key, val)
		}

		if !meta.Has("charset") {
			meta.Set("charset", "utf8")
		}

		if !meta.Has("parseTime") {
			meta.Set("parseTime", "True")
		}

		if !meta.Has("loc") {
			meta.Set("loc", "UTC")
		}

		auth := username

		if password != "" {
			auth = fmt.Sprintf("%s:%s", username, password)
		}

		return "mysql", fmt.Sprintf(
			"%s@tcp(%s:%s)/%s?%s",
			auth,
			cfg.Address,
			port,
			cfg.Name,
			meta.Encode(),
		), nil

	case "postgres", "postgresql":
		username, password := cfg.Username, cfg.Password

		port := cfg.Port

		if port == "" {
			port = "5432"
		}

		u := &url.URL{
			Scheme: "postgres",
			Host:   fmt.Sprintf("%s:%s", cfg.Address, port),
			Path:   "/" + cfg.Name,
		}

		if username != "" {
			if password != "" {
				u.User = url.UserPassword(username, password)
			} else {
				u.User = url.User(username)
			}
		}

		meta := url.Values{}

		for key, val := range cfg.Options {
			meta.Set(key, val)
		}

		if !meta.Has("sslmode") {
			meta.Set("sslmode", "disable")
		}

		u.RawQuery = meta.Encode()

		return "postgres", u.String(), nil

	default:
		return "", "", fmt.Errorf("authz: unknown database driver: %s", cfg.Driver)
	}
}

func openEmbeddedDatastore(engine, uri string, cfg *sqlcommon.Config) (storage.OpenFGADatastore, error) {
	switch engine {
	case "sqlite":
		return sqlite.New(uri, cfg)
	case "mysql":
		return mysql.New(uri, cfg)
	case "postgres":
		return postgres.New(uri, cfg)
	default:
		return nil, fmt.Errorf("authz: unknown database driver: %s", engine)
	}
}

// embedded implements Checker by calling an in-process OpenFGA server
// directly, with its own isolated datastore. There is no network listener
// involved, the server's methods are simply called in-process.
type embedded struct {
	server  *server.Server
	storeID string
	modelID string
}

var _ Checker = (*embedded)(nil)

func newEmbedded(cfg config.Authz, o options) (Checker, error) {
	engine, uri, err := embeddedDSN(cfg)

	if err != nil {
		return nil, err
	}

	if o.wait > 0 {
		return newEmbeddedWaiting(engine, uri, o.wait)
	}

	// The lock covers the bootstrap of the store and the model as well, since
	// servers that start together would otherwise each create their own store.
	release, err := lockMigration(context.Background(), engine, uri)

	if err != nil {
		return nil, err
	}

	defer release()

	err = migrate.RunMigrations(migrate.MigrationConfig{
		Engine:      engine,
		URI:         uri,
		Timeout:     30 * time.Second,
		PingTimeout: 5 * time.Second,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to migrate authz datastore: %w", err)
	}

	ds, err := openEmbeddedDatastore(engine, uri, &sqlcommon.Config{
		MaxTuplesPerWriteField: serverconfig.DefaultMaxTuplesPerWrite,
		MaxTypesPerModelField:  serverconfig.DefaultMaxTypesPerAuthorizationModel,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to open authz datastore: %w", err)
	}

	srv, err := server.NewServerWithOpts(
		server.WithDatastore(ds),
		server.WithMaxAuthorizationModelSizeInBytes(serverconfig.DefaultMaxAuthorizationModelSizeInBytes),
		server.WithResolveNodeLimit(serverconfig.DefaultResolveNodeLimit),
		server.WithResolveNodeBreadthLimit(serverconfig.DefaultResolveNodeBreadthLimit),
	)

	if err != nil {
		ds.Close()

		return nil, fmt.Errorf("failed to start embedded authz server: %w", err)
	}

	e := &embedded{
		server: srv,
	}

	// Closing the server closes the datastore it was given as well.
	if err := e.bootstrap(context.Background(), true); err != nil {
		srv.Close()

		return nil, err
	}

	return e, nil
}

// errNotBootstrapped tells that the store or the model is not there yet and
// that this process must not write it.
var errNotBootstrapped = errors.New("the authz store or model is not written yet")

// waitInterval is how often a waiting server looks again.
var waitInterval = 2 * time.Second

// newEmbeddedWaiting opens a datastore that the migrate command prepares: it
// writes nothing and waits, up to the given time, until the schema is current
// and the store and the model exist.
func newEmbeddedWaiting(engine, uri string, wait time.Duration) (Checker, error) {
	ds, err := openEmbeddedDatastore(engine, uri, &sqlcommon.Config{
		MaxTuplesPerWriteField: serverconfig.DefaultMaxTuplesPerWrite,
		MaxTypesPerModelField:  serverconfig.DefaultMaxTypesPerAuthorizationModel,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to open authz datastore: %w", err)
	}

	srv, err := server.NewServerWithOpts(
		server.WithDatastore(ds),
		server.WithMaxAuthorizationModelSizeInBytes(serverconfig.DefaultMaxAuthorizationModelSizeInBytes),
		server.WithResolveNodeLimit(serverconfig.DefaultResolveNodeLimit),
		server.WithResolveNodeBreadthLimit(serverconfig.DefaultResolveNodeBreadthLimit),
	)

	if err != nil {
		ds.Close()

		return nil, fmt.Errorf("failed to start embedded authz server: %w", err)
	}

	e := &embedded{
		server: srv,
	}

	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	for {
		err = e.prepared(ctx)

		if err == nil {
			return e, nil
		}

		slog.Info(
			"Waiting for authz migrations",
			slog.Any("reason", err),
		)

		select {
		case <-ctx.Done():
			srv.Close()

			return nil, fmt.Errorf("authz datastore is not migrated, run the database migrate command: %w", err)
		case <-time.After(waitInterval):
		}
	}
}

// prepared looks, without writing, whether the schema is current and the
// store and the model exist.
func (e *embedded) prepared(ctx context.Context) error {
	status, err := e.server.IsReady(ctx)

	if err != nil {
		return err
	}

	if !status {
		return errors.New("the schema of the datastore is not current")
	}

	return e.bootstrap(ctx, false)
}

func (e *embedded) bootstrap(ctx context.Context, create bool) error {
	storeID, err := e.resolveStore(ctx, create)

	if err != nil {
		return err
	}

	e.storeID = storeID

	model, err := compileModel()

	if err != nil {
		return err
	}

	digest, err := modelDigest(model)

	if err != nil {
		return err
	}

	// Only the newest model counts: when it is the compiled one it is reused,
	// otherwise a new version is written, so an old identical model is never
	// pinned while a different one is the latest.
	existing, err := e.server.ReadAuthorizationModels(ctx, &openfgav1.ReadAuthorizationModelsRequest{
		StoreId:  storeID,
		PageSize: wrapperspb.Int32(1),
	})

	if err != nil {
		return fmt.Errorf("failed to read authz models: %w", err)
	}

	if models := existing.GetAuthorizationModels(); len(models) > 0 {
		latest := models[0]
		latestDigest, err := modelDigest(latest)

		if err != nil {
			return err
		}

		if latestDigest == digest {
			e.modelID = latest.GetId()

			return nil
		}
	}

	if !create {
		return errNotBootstrapped
	}

	written, err := e.server.WriteAuthorizationModel(ctx, &openfgav1.WriteAuthorizationModelRequest{
		StoreId:         storeID,
		SchemaVersion:   model.GetSchemaVersion(),
		TypeDefinitions: model.GetTypeDefinitions(),
		Conditions:      model.GetConditions(),
	})

	if err != nil {
		return fmt.Errorf("failed to write authz model: %w", err)
	}

	e.modelID = written.GetAuthorizationModelId()

	return nil
}

// resolveStore finds the store by its name, across all pages, and creates it
// when it does not exist yet. A page that is missed would create a second,
// empty store and silently deny everything.
func (e *embedded) resolveStore(ctx context.Context, create bool) (string, error) {
	var token string

	for {
		existing, err := e.server.ListStores(ctx, &openfgav1.ListStoresRequest{
			Name:              storeName,
			ContinuationToken: token,
		})

		if err != nil {
			return "", fmt.Errorf("failed to list authz stores: %w", err)
		}

		for _, s := range existing.GetStores() {
			if s.GetName() == storeName {
				return s.GetId(), nil
			}
		}

		token = existing.GetContinuationToken()

		if token == "" {
			break
		}
	}

	if !create {
		return "", errNotBootstrapped
	}

	created, err := e.server.CreateStore(ctx, &openfgav1.CreateStoreRequest{
		Name: storeName,
	})

	if err != nil {
		return "", fmt.Errorf("failed to create authz store: %w", err)
	}

	return created.GetId(), nil
}

func (e *embedded) Check(ctx context.Context, subject, relation, object string) (bool, error) {
	resp, err := e.server.Check(ctx, &openfgav1.CheckRequest{
		StoreId:              e.storeID,
		AuthorizationModelId: e.modelID,
		TupleKey: &openfgav1.CheckRequestTupleKey{
			User:     subject,
			Relation: relation,
			Object:   object,
		},
	})

	if err != nil {
		return false, fmt.Errorf("failed to check authorization: %w", err)
	}

	return resp.GetAllowed(), nil
}

func (e *embedded) Write(ctx context.Context, tuples ...TupleKey) error {
	for _, batch := range batches(tuples) {
		keys := make([]*openfgav1.TupleKey, 0, len(batch))

		for _, t := range batch {
			keys = append(keys, &openfgav1.TupleKey{
				User:     t.Subject,
				Relation: t.Relation,
				Object:   t.Object,
			})
		}

		_, err := e.server.Write(ctx, &openfgav1.WriteRequest{
			StoreId:              e.storeID,
			AuthorizationModelId: e.modelID,
			Writes: &openfgav1.WriteRequestWrites{
				TupleKeys:   keys,
				OnDuplicate: "ignore",
			},
		})

		if err != nil {
			return fmt.Errorf("failed to write authz tuples: %w", err)
		}
	}

	return nil
}

func (e *embedded) Delete(ctx context.Context, tuples ...TupleKey) error {
	for _, batch := range batches(tuples) {
		keys := make([]*openfgav1.TupleKeyWithoutCondition, 0, len(batch))

		for _, t := range batch {
			keys = append(keys, &openfgav1.TupleKeyWithoutCondition{
				User:     t.Subject,
				Relation: t.Relation,
				Object:   t.Object,
			})
		}

		_, err := e.server.Write(ctx, &openfgav1.WriteRequest{
			StoreId:              e.storeID,
			AuthorizationModelId: e.modelID,
			Deletes: &openfgav1.WriteRequestDeletes{
				TupleKeys: keys,
				OnMissing: "ignore",
			},
		})

		if err != nil {
			return fmt.Errorf("failed to delete authz tuples: %w", err)
		}
	}

	return nil
}

func (e *embedded) Read(ctx context.Context, object string, relations ...string) ([]TupleKey, error) {
	return e.read(ctx, &openfgav1.ReadRequestTupleKey{Object: object}, relations...)
}

func (e *embedded) ReadByUser(ctx context.Context, subject, objectType string, relations ...string) ([]TupleKey, error) {
	return e.read(ctx, &openfgav1.ReadRequestTupleKey{Object: objectType + ":", User: subject}, relations...)
}

func (e *embedded) ReadAll(ctx context.Context) ([]TupleKey, error) {
	return e.read(ctx, nil)
}

// read pages through every tuple matching tupleKey, keeping only the given
// relations when any are provided.
func (e *embedded) read(ctx context.Context, tupleKey *openfgav1.ReadRequestTupleKey, relations ...string) ([]TupleKey, error) {
	wanted := make(map[string]bool, len(relations))

	for _, r := range relations {
		wanted[r] = true
	}

	results := make([]TupleKey, 0)

	var token string

	for {
		resp, err := e.server.Read(ctx, &openfgav1.ReadRequest{
			StoreId:           e.storeID,
			TupleKey:          tupleKey,
			ContinuationToken: token,
		})

		if err != nil {
			return nil, fmt.Errorf("failed to read authz tuples: %w", err)
		}

		for _, tuple := range resp.GetTuples() {
			if len(wanted) > 0 && !wanted[tuple.GetKey().GetRelation()] {
				continue
			}

			results = append(results, toTupleKey(tuple))
		}

		token = resp.GetContinuationToken()

		if token == "" {
			return results, nil
		}
	}
}

func (e *embedded) ListObjects(ctx context.Context, subject, relation, objectType string) ([]string, error) {
	resp, err := e.server.ListObjects(ctx, &openfgav1.ListObjectsRequest{
		StoreId:              e.storeID,
		AuthorizationModelId: e.modelID,
		Type:                 objectType,
		Relation:             relation,
		User:                 subject,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to list authz objects: %w", err)
	}

	return resp.GetObjects(), nil
}

func (e *embedded) Ready(ctx context.Context) error {
	ready, err := e.server.IsReady(ctx)

	if err != nil {
		return fmt.Errorf("failed to check authz readiness: %w", err)
	}

	if !ready {
		return fmt.Errorf("authz server is not ready")
	}

	return nil
}

func (e *embedded) Close() error {
	e.server.Close()

	return nil
}

func toTupleKey(tuple *openfgav1.Tuple) TupleKey {
	key := tuple.GetKey()
	result := TupleKey{
		Object:   key.GetObject(),
		Relation: key.GetRelation(),
		Subject:  key.GetUser(),
	}

	if ts := tuple.GetTimestamp(); ts != nil {
		result.CreatedAt = ts.AsTime()
	}

	return result
}
