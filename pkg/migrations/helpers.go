package migrations

import (
	"context"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect"
)

// dropIndex drops an index of a table on every supported database. MySQL and
// MariaDB name the table of an index and bun omits it for a plain DROP INDEX.
func dropIndex(ctx context.Context, db *bun.DB, table, index string) error {
	if db.Dialect().Name() == dialect.MySQL {
		_, err := db.ExecContext(
			ctx,
			fmt.Sprintf("ALTER TABLE `%s` DROP INDEX `%s`", table, index),
		)

		// Error 1553: a foreign key of the table relies on the index and the
		// server refuses to drop it. The index goes away with the table, which
		// the down step of the table does.
		if err != nil && strings.Contains(err.Error(), "Error 1553") {
			return nil
		}

		return err
	}

	_, err := db.NewDropIndex().
		IfExists().
		Index(index).
		Exec(ctx)

	return err
}
