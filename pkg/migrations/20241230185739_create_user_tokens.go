package migrations

import (
	"context"
	"time"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type UserToken struct {
			bun.BaseModel `bun:"table:user_tokens"`

			ID     string `bun:",pk,type:varchar(26)"`
			UserID string `bun:"type:varchar(26)"`
			Kind   string `bun:"type:varchar(128)"`
			// Token holds the hash of the secret, never the secret.
			Token     string     `bun:",unique,type:varchar(128)"`
			Name      string     `bun:"type:varchar(255)"`
			Prefix    string     `bun:"type:varchar(16)"`
			Scope     string     `bun:"type:varchar(16)"`
			ExpiresAt *time.Time `bun:",nullzero"`
			LastUsed  *time.Time `bun:"last_used_at,nullzero"`
			RevokedAt *time.Time `bun:",nullzero"`
			CreatedAt time.Time  `bun:",nullzero,notnull,default:current_timestamp"`
			UpdatedAt time.Time  `bun:",nullzero,notnull,default:current_timestamp"`
		}

		_, err := db.NewCreateTable().
			Model((*UserToken)(nil)).
			WithForeignKeys().
			ForeignKey(`(user_id) REFERENCES users (id) ON DELETE CASCADE`).
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		type UserToken struct {
			bun.BaseModel `bun:"table:user_tokens"`
		}

		_, err := db.NewDropTable().
			Model((*UserToken)(nil)).
			IfExists().
			Exec(ctx)

		return err
	})
}
