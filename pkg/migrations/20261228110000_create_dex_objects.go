package migrations

import (
	"context"

	dexstore "github.com/kleister/kleister-api/pkg/authn/dex/store"
	"github.com/uptrace/bun"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		// The storage of the embedded Dex owns the definition of its table.
		return dexstore.CreateTable(ctx, db)
	}, func(ctx context.Context, db *bun.DB) error {
		return dexstore.DropTable(ctx, db)
	})
}
