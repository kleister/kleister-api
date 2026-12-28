package migrations

import (
	"context"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type UserToken struct {
			bun.BaseModel `bun:"table:user_tokens"`

			ID     string `bun:",pk,type:varchar(26)"`
			UserID string `bun:"type:varchar(26)"`
		}

		_, err := db.NewCreateIndex().
			Model((*UserToken)(nil)).
			Index("user_tokens_user_id_idx").
			Column("user_id").
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		return dropIndex(ctx, db, "user_tokens", "user_tokens_user_id_idx")
	})
}
