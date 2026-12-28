package migrations

import (
	"context"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect"
)

// dropIndex removes an index of a table when it exists. MySQL and MariaDB
// only drop an index together with its table and have no portable guard, the
// other dialects drop it by name.
func dropIndex(ctx context.Context, db *bun.DB, table, index string) error {
	if db.Dialect().Name() == dialect.MySQL {
		var count int

		if err := db.NewSelect().
			TableExpr("information_schema.statistics").
			ColumnExpr("COUNT(*)").
			Where("table_schema = DATABASE()").
			Where("table_name = ?", table).
			Where("index_name = ?", index).
			Scan(ctx, &count); err != nil {
			return err
		}

		if count == 0 {
			return nil
		}

		// The unique indexes lead with the column of a foreign key, which
		// then uses them and refuses to let go while the checks are on. The
		// setting belongs to a connection, so all three statements share one.
		conn, err := db.Conn(ctx)

		if err != nil {
			return err
		}

		defer func() { _ = conn.Close() }()

		if _, err := conn.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 0"); err != nil {
			return err
		}

		_, err = conn.ExecContext(ctx, "ALTER TABLE ? DROP INDEX ?", bun.Ident(table), bun.Ident(index))

		if _, rerr := conn.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 1"); err == nil {
			err = rerr
		}

		return err
	}

	_, err := db.NewDropIndex().
		IfExists().
		Index(index).
		Exec(ctx)

	return err
}
