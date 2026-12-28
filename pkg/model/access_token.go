package model

import (
	"context"
	"strings"
	"time"

	"github.com/dchest/uniuri"
	"github.com/uptrace/bun"
)

var (
	_ bun.BeforeAppendModelHook = (*AccessToken)(nil)
)

const (
	// AccessScopeRead lets a token read only.
	AccessScopeRead = "read"

	// AccessScopeWrite lets a token do whatever its owner may do.
	AccessScopeWrite = "write"
)

// AccessToken defines the model for access_tokens table. Only the hash of the
// secret is stored, the secret is shown once when the token is created.
type AccessToken struct {
	bun.BaseModel `bun:"table:access_tokens"`

	ID         string    `bun:",pk,type:varchar(20)"`
	UserID     string    `bun:"type:varchar(20)"`
	User       *User     `bun:"rel:belongs-to,join:user_id=id"`
	Kind       string    `bun:"type:varchar(20)"`
	Name       string    `bun:"type:varchar(255)"`
	Hint       string    `bun:"type:varchar(64)"`
	Hash       string    `bun:",unique,type:varchar(64)"`
	Scope      string    `bun:"type:varchar(20)"`
	ExpiresAt  time.Time `bun:",nullzero"`
	LastUsedAt time.Time `bun:",nullzero"`
	RevokedAt  time.Time `bun:",nullzero"`
	CreatedAt  time.Time `bun:",nullzero,notnull,default:current_timestamp"`
	UpdatedAt  time.Time `bun:",nullzero,notnull,default:current_timestamp"`
}

// BeforeAppendModel implements the bun hook interface.
func (m *AccessToken) BeforeAppendModel(_ context.Context, query bun.Query) error {
	switch query.(type) {
	case *bun.InsertQuery:
		if m.ID == "" {
			m.ID = strings.ToLower(uniuri.NewLen(uniuri.UUIDLen))
		}

		m.CreatedAt = time.Now()
		m.UpdatedAt = time.Now()
	case *bun.UpdateQuery:
		m.UpdatedAt = time.Now()
	}

	return nil
}

// Expired tells whether the token is past its expiry.
func (m *AccessToken) Expired(now time.Time) bool {
	return !m.ExpiresAt.IsZero() && !now.Before(m.ExpiresAt)
}

// Revoked tells whether the token was revoked.
func (m *AccessToken) Revoked() bool {
	return !m.RevokedAt.IsZero()
}
