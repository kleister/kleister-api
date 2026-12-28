// Package store keeps the data of an embedded Dex in a SQL database through
// bun, for SQLite, PostgreSQL and MariaDB. It implements the whole
// storage.Storage interface of Dex on one generic table, so it needs no driver
// of its own and no CGO. Dex's own conformance suite runs against it.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dexidp/dex/storage"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect"
)

// Table is the name of the table, created by CreateTable.
const Table = "dex_objects"

// Kinds of objects, the first part of the key of a row.
const (
	kindAuthRequest    = "auth_request"
	kindAuthCode       = "auth_code"
	kindClient         = "client"
	kindRefresh        = "refresh_token"
	kindPassword       = "password"
	kindOfflineSession = "offline_session"
	kindUserIdentity   = "user_identity"
	kindAuthSession    = "auth_session"
	kindConnector      = "connector"
	kindDeviceRequest  = "device_request"
	kindDeviceToken    = "device_token"
	kindKeys           = "keys"

	// keysID is the one row of the keys.
	keysID = "keys"
)

var _ storage.Storage = (*Store)(nil)

// Store is the storage of Dex on a bun database.
type Store struct {
	db *bun.DB

	// SQLite has one writer at a time, so writes take turns in the process.
	// The other databases need no lock, updates compare the version of a row.
	serial bool
	mu     sync.Mutex
}

// object is a row of the table.
type object struct {
	bun.BaseModel `bun:"table:dex_objects"`

	Kind      string     `bun:"kind,pk"`
	ID        string     `bun:"id,pk"`
	Data      string     `bun:"data"`
	ExpiresAt *time.Time `bun:"expires_at"`
	Version   int64      `bun:"version"`
}

// New creates the storage on the database, the table must exist, see
// CreateTable. The database stays open when the storage is closed, it belongs
// to the caller.
func New(db *bun.DB) *Store {
	return &Store{db: db, serial: db.Dialect().Name() == dialect.SQLite}
}

// CreateTable creates the table and its index.
func CreateTable(ctx context.Context, db *bun.DB) error {
	text, instant, id := "text", "timestamp", "varchar(512)"

	switch db.Dialect().Name() {
	case dialect.PG:
		instant = "timestamptz"
	case dialect.MySQL:
		// Identifiers are case sensitive, the default collation is not.
		text, instant, id = "longtext", "datetime(6)", "varchar(512) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
	}

	if _, err := db.ExecContext(ctx, fmt.Sprintf(
		"CREATE TABLE %s (kind varchar(32) NOT NULL, id %s NOT NULL, data %s NOT NULL, expires_at %s NULL, version bigint NOT NULL DEFAULT 0, PRIMARY KEY (kind, id))",
		Table, id, text, instant,
	)); err != nil {
		return err
	}

	_, err := db.ExecContext(ctx, fmt.Sprintf("CREATE INDEX %s_expires_at_idx ON %s (expires_at)", Table, Table))

	return err
}

// DropTable removes the table and with it the index.
func DropTable(ctx context.Context, db *bun.DB) error {
	_, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+Table)

	return err
}

// Close does nothing, the database belongs to the caller.
func (s *Store) Close() error {
	return nil
}

// alreadyExists tells a violation of the primary key from other errors.
func alreadyExists(err error) bool {
	message := strings.ToLower(err.Error())

	return strings.Contains(message, "unique constraint") ||
		strings.Contains(message, "duplicate key") ||
		strings.Contains(message, "duplicate entry")
}

// write runs a statement that changes rows, one at a time on SQLite.
func (s *Store) write(fn func() error) error {
	if s.serial {
		s.mu.Lock()
		defer s.mu.Unlock()
	}

	return fn()
}

// attempts is how often an update that lost against a concurrent one is made
// again.
const attempts = 200

// errConflict tells an update that found its row changed meanwhile.
var errConflict = errors.New("the object was changed concurrently")

// update reads, changes and writes an object without holding a lock: the write
// only happens when the version of the row is still the one that was read, and
// a lost race runs the whole update again, which is why an updater may run more
// than once. The databases need no particular isolation for that. SQLite takes
// turns instead, it has one writer anyway.
func (s *Store) update(ctx context.Context, kind, id string, missing bool, step func(row *object, found bool) error) error {
	if s.serial {
		s.mu.Lock()
		defer s.mu.Unlock()
	}

	var err error

	for attempt := 1; attempt <= attempts; attempt++ {
		row := &object{}
		found := true

		if err = s.db.NewSelect().
			Model(row).
			Where("kind = ?", kind).
			Where("id = ?", id).
			Scan(ctx); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}

			if !missing {
				return storage.ErrNotFound
			}

			row, found = &object{Kind: kind, ID: id}, false
		}

		version := row.Version

		if err = step(row, found); err != nil {
			return err
		}

		if err = s.save(ctx, row, found, version); !errors.Is(err, errConflict) {
			return err
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(rand.IntN(3*attempt)) * 100 * time.Microsecond):
		}
	}

	return err
}

// save writes a row that update changed, or inserts it when it is new.
func (s *Store) save(ctx context.Context, row *object, found bool, version int64) error {
	if !found {
		row.Version = 0

		if _, err := s.db.NewInsert().Model(row).Exec(ctx); err != nil {
			if alreadyExists(err) {
				return errConflict
			}

			return err
		}

		return nil
	}

	res, err := s.db.NewUpdate().
		Model((*object)(nil)).
		Set("data = ?", row.Data).
		Set("expires_at = ?", row.ExpiresAt).
		Set("version = ?", version+1).
		Where("kind = ?", row.Kind).
		Where("id = ?", row.ID).
		Where("version = ?", version).
		Exec(ctx)

	if err != nil {
		return err
	}

	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return errConflict
	}

	return nil
}

func utc(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}

	value := t.UTC()

	return &value
}

func encode(v any) (string, error) {
	data, err := json.Marshal(v)

	return string(data), err
}

func create[T any](ctx context.Context, s *Store, kind, id string, value T, expires *time.Time) error {
	data, err := encode(value)

	if err != nil {
		return fmt.Errorf("failed to encode the %s: %w", kind, err)
	}

	return s.write(func() error {
		_, err := s.db.NewInsert().
			Model(&object{Kind: kind, ID: id, Data: data, ExpiresAt: expires}).
			Exec(ctx)

		if err != nil && alreadyExists(err) {
			return storage.ErrAlreadyExists
		}

		return err
	})
}

func decode[T any](kind string, data string) (T, error) {
	var value T

	if err := json.Unmarshal([]byte(data), &value); err != nil {
		return value, fmt.Errorf("failed to decode the %s: %w", kind, err)
	}

	return value, nil
}

func fetch[T any](ctx context.Context, s *Store, kind, id string) (T, error) {
	var zero T

	row := &object{}

	if err := s.db.NewSelect().
		Model(row).
		Where("kind = ?", kind).
		Where("id = ?", id).
		Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return zero, storage.ErrNotFound
		}

		return zero, err
	}

	return decode[T](kind, row.Data)
}

func list[T any](ctx context.Context, s *Store, kind string) ([]T, error) {
	rows := []*object{}

	if err := s.db.NewSelect().
		Model(&rows).
		Where("kind = ?", kind).
		Order("id").
		Scan(ctx); err != nil {
		return nil, err
	}

	values := make([]T, 0, len(rows))

	for _, row := range rows {
		value, err := decode[T](kind, row.Data)

		if err != nil {
			return nil, err
		}

		values = append(values, value)
	}

	return values, nil
}

func remove(ctx context.Context, s *Store, kind, id string) error {
	return s.write(func() error {
		res, err := s.db.NewDelete().
			Model((*object)(nil)).
			Where("kind = ?", kind).
			Where("id = ?", id).
			Exec(ctx)

		if err != nil {
			return err
		}

		if n, err := res.RowsAffected(); err == nil && n == 0 {
			return storage.ErrNotFound
		}

		return nil
	})
}

// change lets the updater change an object that exists.
func change[T any](ctx context.Context, s *Store, kind, id string, updater func(T) (T, error), expiry func(T) *time.Time) error {
	return s.update(ctx, kind, id, false, func(row *object, _ bool) error {
		old, err := decode[T](kind, row.Data)

		if err != nil {
			return err
		}

		updated, err := updater(old)

		if err != nil {
			return err
		}

		data, err := encode(updated)

		if err != nil {
			return fmt.Errorf("failed to encode the %s: %w", kind, err)
		}

		row.Data = data
		row.ExpiresAt = nil

		if expiry != nil {
			row.ExpiresAt = expiry(updated)
		}

		return nil
	})
}

// pair is the id of an object that belongs to a user and a connector. The
// length of the first part makes it unambiguous whatever the parts contain.
func pair(user, connector string) string {
	return strconv.Itoa(len(user)) + ":" + user + connector
}

// email is the id of a password, addresses are not case sensitive.
func email(address string) string {
	return strings.ToLower(address)
}

func expires(t time.Time) *time.Time { return utc(t) }

// sessionExpiry is the earlier of the two ends of a session.
func sessionExpiry(s storage.AuthSession) *time.Time {
	switch {
	case s.AbsoluteExpiry.IsZero():
		return utc(s.IdleExpiry)
	case s.IdleExpiry.IsZero():
		return utc(s.AbsoluteExpiry)
	case s.IdleExpiry.Before(s.AbsoluteExpiry):
		return utc(s.IdleExpiry)
	}

	return utc(s.AbsoluteExpiry)
}

// CreateAuthRequest implements storage.Storage.
func (s *Store) CreateAuthRequest(ctx context.Context, a storage.AuthRequest) error {
	return create(ctx, s, kindAuthRequest, a.ID, a, expires(a.Expiry))
}

// CreateClient implements storage.Storage.
func (s *Store) CreateClient(ctx context.Context, c storage.Client) error {
	return create(ctx, s, kindClient, c.ID, c, nil)
}

// CreateAuthCode implements storage.Storage.
func (s *Store) CreateAuthCode(ctx context.Context, c storage.AuthCode) error {
	return create(ctx, s, kindAuthCode, c.ID, c, expires(c.Expiry))
}

// CreateRefresh implements storage.Storage.
func (s *Store) CreateRefresh(ctx context.Context, r storage.RefreshToken) error {
	return create(ctx, s, kindRefresh, r.ID, r, nil)
}

// CreatePassword implements storage.Storage.
func (s *Store) CreatePassword(ctx context.Context, p storage.Password) error {
	return create(ctx, s, kindPassword, email(p.Email), p, nil)
}

// CreateOfflineSessions implements storage.Storage.
func (s *Store) CreateOfflineSessions(ctx context.Context, o storage.OfflineSessions) error {
	return create(ctx, s, kindOfflineSession, pair(o.UserID, o.ConnID), o, nil)
}

// CreateUserIdentity implements storage.Storage.
func (s *Store) CreateUserIdentity(ctx context.Context, u storage.UserIdentity) error {
	return create(ctx, s, kindUserIdentity, pair(u.UserID, u.ConnectorID), u, nil)
}

// CreateAuthSession implements storage.Storage.
func (s *Store) CreateAuthSession(ctx context.Context, a storage.AuthSession) error {
	return create(ctx, s, kindAuthSession, a.ID, a, sessionExpiry(a))
}

// CreateConnector implements storage.Storage.
func (s *Store) CreateConnector(ctx context.Context, c storage.Connector) error {
	return create(ctx, s, kindConnector, c.ID, c, nil)
}

// CreateDeviceRequest implements storage.Storage.
func (s *Store) CreateDeviceRequest(ctx context.Context, d storage.DeviceRequest) error {
	return create(ctx, s, kindDeviceRequest, d.UserCode, d, expires(d.Expiry))
}

// CreateDeviceToken implements storage.Storage.
func (s *Store) CreateDeviceToken(ctx context.Context, d storage.DeviceToken) error {
	return create(ctx, s, kindDeviceToken, d.DeviceCode, d, expires(d.Expiry))
}

// GetAuthRequest implements storage.Storage.
func (s *Store) GetAuthRequest(ctx context.Context, id string) (storage.AuthRequest, error) {
	return fetch[storage.AuthRequest](ctx, s, kindAuthRequest, id)
}

// GetAuthCode implements storage.Storage.
func (s *Store) GetAuthCode(ctx context.Context, id string) (storage.AuthCode, error) {
	return fetch[storage.AuthCode](ctx, s, kindAuthCode, id)
}

// GetClient implements storage.Storage.
func (s *Store) GetClient(ctx context.Context, id string) (storage.Client, error) {
	return fetch[storage.Client](ctx, s, kindClient, id)
}

// GetKeys implements storage.Storage, keys that were never written are empty.
func (s *Store) GetKeys(ctx context.Context) (storage.Keys, error) {
	keys, err := fetch[storage.Keys](ctx, s, kindKeys, keysID)

	if errors.Is(err, storage.ErrNotFound) {
		return storage.Keys{}, nil
	}

	return keys, err
}

// GetRefresh implements storage.Storage.
func (s *Store) GetRefresh(ctx context.Context, id string) (storage.RefreshToken, error) {
	return fetch[storage.RefreshToken](ctx, s, kindRefresh, id)
}

// GetPassword implements storage.Storage.
func (s *Store) GetPassword(ctx context.Context, address string) (storage.Password, error) {
	return fetch[storage.Password](ctx, s, kindPassword, email(address))
}

// GetOfflineSessions implements storage.Storage.
func (s *Store) GetOfflineSessions(ctx context.Context, userID, connID string) (storage.OfflineSessions, error) {
	return fetch[storage.OfflineSessions](ctx, s, kindOfflineSession, pair(userID, connID))
}

// GetUserIdentity implements storage.Storage.
func (s *Store) GetUserIdentity(ctx context.Context, userID, connectorID string) (storage.UserIdentity, error) {
	return fetch[storage.UserIdentity](ctx, s, kindUserIdentity, pair(userID, connectorID))
}

// GetAuthSession implements storage.Storage.
func (s *Store) GetAuthSession(ctx context.Context, id string) (storage.AuthSession, error) {
	return fetch[storage.AuthSession](ctx, s, kindAuthSession, id)
}

// GetConnector implements storage.Storage.
func (s *Store) GetConnector(ctx context.Context, id string) (storage.Connector, error) {
	return fetch[storage.Connector](ctx, s, kindConnector, id)
}

// GetDeviceRequest implements storage.Storage.
func (s *Store) GetDeviceRequest(ctx context.Context, userCode string) (storage.DeviceRequest, error) {
	return fetch[storage.DeviceRequest](ctx, s, kindDeviceRequest, userCode)
}

// GetDeviceToken implements storage.Storage.
func (s *Store) GetDeviceToken(ctx context.Context, deviceCode string) (storage.DeviceToken, error) {
	return fetch[storage.DeviceToken](ctx, s, kindDeviceToken, deviceCode)
}

// ListClients implements storage.Storage.
func (s *Store) ListClients(ctx context.Context) ([]storage.Client, error) {
	return list[storage.Client](ctx, s, kindClient)
}

// ListRefreshTokens implements storage.Storage.
func (s *Store) ListRefreshTokens(ctx context.Context) ([]storage.RefreshToken, error) {
	return list[storage.RefreshToken](ctx, s, kindRefresh)
}

// ListPasswords implements storage.Storage.
func (s *Store) ListPasswords(ctx context.Context) ([]storage.Password, error) {
	return list[storage.Password](ctx, s, kindPassword)
}

// ListConnectors implements storage.Storage.
func (s *Store) ListConnectors(ctx context.Context) ([]storage.Connector, error) {
	return list[storage.Connector](ctx, s, kindConnector)
}

// ListUserIdentities implements storage.Storage.
func (s *Store) ListUserIdentities(ctx context.Context) ([]storage.UserIdentity, error) {
	return list[storage.UserIdentity](ctx, s, kindUserIdentity)
}

// ListAuthSessions implements storage.Storage.
func (s *Store) ListAuthSessions(ctx context.Context) ([]storage.AuthSession, error) {
	return list[storage.AuthSession](ctx, s, kindAuthSession)
}

// DeleteAuthRequest implements storage.Storage.
func (s *Store) DeleteAuthRequest(ctx context.Context, id string) error {
	return remove(ctx, s, kindAuthRequest, id)
}

// DeleteAuthCode implements storage.Storage.
func (s *Store) DeleteAuthCode(ctx context.Context, code string) error {
	return remove(ctx, s, kindAuthCode, code)
}

// DeleteDeviceToken implements storage.Storage.
func (s *Store) DeleteDeviceToken(ctx context.Context, deviceCode string) error {
	return remove(ctx, s, kindDeviceToken, deviceCode)
}

// DeleteClient implements storage.Storage.
func (s *Store) DeleteClient(ctx context.Context, id string) error {
	return remove(ctx, s, kindClient, id)
}

// DeleteRefresh implements storage.Storage.
func (s *Store) DeleteRefresh(ctx context.Context, id string) error {
	return remove(ctx, s, kindRefresh, id)
}

// DeletePassword implements storage.Storage.
func (s *Store) DeletePassword(ctx context.Context, address string) error {
	return remove(ctx, s, kindPassword, email(address))
}

// DeleteOfflineSessions implements storage.Storage.
func (s *Store) DeleteOfflineSessions(ctx context.Context, userID, connID string) error {
	return remove(ctx, s, kindOfflineSession, pair(userID, connID))
}

// DeleteUserIdentity implements storage.Storage.
func (s *Store) DeleteUserIdentity(ctx context.Context, userID, connectorID string) error {
	return remove(ctx, s, kindUserIdentity, pair(userID, connectorID))
}

// DeleteAuthSession implements storage.Storage.
func (s *Store) DeleteAuthSession(ctx context.Context, id string) error {
	return remove(ctx, s, kindAuthSession, id)
}

// DeleteConnector implements storage.Storage.
func (s *Store) DeleteConnector(ctx context.Context, id string) error {
	return remove(ctx, s, kindConnector, id)
}

// UpdateClient implements storage.Storage.
func (s *Store) UpdateClient(ctx context.Context, id string, updater func(storage.Client) (storage.Client, error)) error {
	return change(ctx, s, kindClient, id, updater, nil)
}

// UpdateKeys implements storage.Storage. The updater gets empty keys the first
// time, which then are inserted.
func (s *Store) UpdateKeys(ctx context.Context, updater func(storage.Keys) (storage.Keys, error)) error {
	return s.update(ctx, kindKeys, keysID, true, func(row *object, found bool) error {
		keys := storage.Keys{}

		if found {
			var err error

			if keys, err = decode[storage.Keys](kindKeys, row.Data); err != nil {
				return err
			}
		}

		updated, err := updater(keys)

		if err != nil {
			return err
		}

		row.Data, err = encode(updated)

		if err != nil {
			return fmt.Errorf("failed to encode the keys: %w", err)
		}

		return nil
	})
}

// UpdateAuthRequest implements storage.Storage.
func (s *Store) UpdateAuthRequest(ctx context.Context, id string, updater func(storage.AuthRequest) (storage.AuthRequest, error)) error {
	return change(ctx, s, kindAuthRequest, id, updater, func(a storage.AuthRequest) *time.Time { return expires(a.Expiry) })
}

// UpdateRefreshToken implements storage.Storage.
func (s *Store) UpdateRefreshToken(ctx context.Context, id string, updater func(storage.RefreshToken) (storage.RefreshToken, error)) error {
	return change(ctx, s, kindRefresh, id, updater, nil)
}

// UpdatePassword implements storage.Storage.
func (s *Store) UpdatePassword(ctx context.Context, address string, updater func(storage.Password) (storage.Password, error)) error {
	return change(ctx, s, kindPassword, email(address), updater, nil)
}

// UpdateOfflineSessions implements storage.Storage.
func (s *Store) UpdateOfflineSessions(ctx context.Context, userID, connID string, updater func(storage.OfflineSessions) (storage.OfflineSessions, error)) error {
	return change(ctx, s, kindOfflineSession, pair(userID, connID), updater, nil)
}

// UpdateUserIdentity implements storage.Storage.
func (s *Store) UpdateUserIdentity(ctx context.Context, userID, connectorID string, updater func(storage.UserIdentity) (storage.UserIdentity, error)) error {
	return change(ctx, s, kindUserIdentity, pair(userID, connectorID), updater, nil)
}

// UpdateAuthSession implements storage.Storage.
func (s *Store) UpdateAuthSession(ctx context.Context, id string, updater func(storage.AuthSession) (storage.AuthSession, error)) error {
	return change(ctx, s, kindAuthSession, id, updater, sessionExpiry)
}

// UpdateConnector implements storage.Storage.
func (s *Store) UpdateConnector(ctx context.Context, id string, updater func(storage.Connector) (storage.Connector, error)) error {
	return change(ctx, s, kindConnector, id, updater, nil)
}

// UpdateDeviceToken implements storage.Storage.
func (s *Store) UpdateDeviceToken(ctx context.Context, deviceCode string, updater func(storage.DeviceToken) (storage.DeviceToken, error)) error {
	return change(ctx, s, kindDeviceToken, deviceCode, updater, func(d storage.DeviceToken) *time.Time { return expires(d.Expiry) })
}

// GarbageCollect implements storage.Storage, it removes what has expired
// before now and tells when the next round is due.
func (s *Store) GarbageCollect(ctx context.Context, now time.Time) (storage.GCResult, error) {
	var result storage.GCResult

	now = now.UTC()

	for _, step := range []struct {
		kind  string
		count *int64
	}{
		{kindAuthCode, &result.AuthCodes},
		{kindAuthRequest, &result.AuthRequests},
		{kindDeviceRequest, &result.DeviceRequests},
		{kindDeviceToken, &result.DeviceTokens},
		{kindAuthSession, &result.AuthSessions},
	} {
		err := s.write(func() error {
			res, err := s.db.NewDelete().
				Model((*object)(nil)).
				Where("kind = ?", step.kind).
				Where("expires_at IS NOT NULL").
				Where("expires_at < ?", now).
				Exec(ctx)

			if err != nil {
				return err
			}

			*step.count, err = res.RowsAffected()

			return err
		})

		if err != nil {
			return result, fmt.Errorf("failed to collect the %s: %w", step.kind, err)
		}
	}

	var live []time.Time

	if err := s.db.NewSelect().
		Model((*object)(nil)).
		Column("expires_at").
		Where("kind = ?", kindAuthRequest).
		Where("expires_at IS NOT NULL").
		Order("expires_at").
		Limit(storage.GCDueCount).
		Scan(ctx, &live); err != nil {
		return result, fmt.Errorf("failed to find the next collection: %w", err)
	}

	result.Due = storage.GCDue(live)

	return result, nil
}
