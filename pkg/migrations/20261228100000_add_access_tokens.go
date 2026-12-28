package migrations

import (
	"context"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect"
)

func init() {
	Migrations.MustRegister(func(ctx context.Context, db *bun.DB) error {
		kind := "timestamp"

		switch db.Dialect().Name() {
		case dialect.PG:
			kind = "timestamptz"
		case dialect.MySQL:
			kind = "datetime"
		}

		for _, column := range []struct{ name, definition string }{
			{"name", "varchar(255) NULL"},
			{"prefix", "varchar(16) NULL"},
			{"scope", "varchar(16) NULL"},
			{"expires_at", kind + " NULL"},
			{"last_used_at", kind + " NULL"},
			{"revoked_at", kind + " NULL"},
		} {
			if _, err := db.NewAddColumn().
				Table("user_tokens").
				ColumnExpr("? "+column.definition, bun.Ident(column.name)).
				Exec(ctx); err != nil {
				return err
			}
		}

		// Service accounts are users without a person behind them.
		_, err := db.NewAddColumn().
			Table("users").
			ColumnExpr("kind varchar(16) NOT NULL DEFAULT 'user'").
			Exec(ctx)

		return err
	}, func(ctx context.Context, db *bun.DB) error {
		if _, err := db.NewDropColumn().
			Table("users").
			Column("kind").
			Exec(ctx); err != nil {
			return err
		}

		for _, column := range []string{"revoked_at", "last_used_at", "expires_at", "scope", "prefix", "name"} {
			if _, err := db.NewDropColumn().
				Table("user_tokens").
				Column(column).
				Exec(ctx); err != nil {
				return err
			}
		}

		return nil
	})
}
