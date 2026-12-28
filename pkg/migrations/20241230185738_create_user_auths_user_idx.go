package migrations

import (
	"context"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type UserAuth struct {
			bun.BaseModel `bun:"table:user_auths"`

			ID     string `bun:",pk,type:varchar(26)"`
			UserID string `bun:"type:varchar(26)"`
		}

		_, err := db.NewCreateIndex().
			Model((*UserAuth)(nil)).
			Index("user_auths_user_id_idx").
			Column("user_id").
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		return dropIndex(ctx, db, "user_auths", "user_auths_user_id_idx")
	})
}
