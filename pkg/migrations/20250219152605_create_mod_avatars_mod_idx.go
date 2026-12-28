package migrations

import (
	"context"

	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		type ModAvatar struct {
			bun.BaseModel `bun:"table:mod_avatars"`

			ID    string `bun:",pk,type:varchar(26)"`
			ModID string `bun:"type:varchar(26)"`
		}

		_, err := db.NewCreateIndex().
			Model((*ModAvatar)(nil)).
			Index("mod_avatars_mod_id_idx").
			Column("mod_id").
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		return dropIndex(ctx, db, "mod_avatars", "mod_avatars_mod_id_idx")
	})
}
