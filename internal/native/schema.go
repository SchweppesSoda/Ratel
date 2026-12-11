package native

import (
	"context"
	"database/sql"
	"strings"
)

// The product's five timestamp triggers update the inserted/updated row, all
// with WHERE id = NEW.id. Match the reviewed definitions, including their
// table and names, before allowing native mutation with triggers installed.
var timestampTriggers = map[string]string{
	"threads_created_at_ms_after_insert": "a2d069cabb0396cf00fe2275fdbd19cb259231a1aea82ecc3edf4935fd8d7c5c",
	"threads_created_at_ms_after_update": "4508e1771b42e6a9e4332fefdf16c1f8960f74d3d298f718b28ef928875e5e76",
	"threads_recency_at_after_insert":    "f8b489d82385b398c81354d7aeb0041164ea33e1f800be327708190ee83cf276",
	"threads_updated_at_ms_after_insert": "46df6b8634993fad2bb6b9243c6eccb696eb659fb304039d5d9f5f95c2267fa1",
	"threads_updated_at_ms_after_update": "4d54241e85f63e2c7db6ab7454238f367ebc89501ebfacad8bc790fdaf508595",
}

func checkWriteTriggers(ctx context.Context, tx *sql.Tx) (string, error) {
	rows, e := tx.QueryContext(ctx, "SELECT name,tbl_name,sql FROM sqlite_schema WHERE type='trigger'")
	if e != nil {
		return "", e
	}
	defer rows.Close()
	for rows.Next() {
		var name, table, body string
		if e = rows.Scan(&name, &table, &body); e != nil {
			return "", e
		}
		if table != "threads" || timestampTriggers[name] != sha([]byte(strings.ReplaceAll(body, "\r\n", "\n"))) {
			return "unqualified SQLite triggers may enlarge the native mutation scope", nil
		}
	}
	return "", rows.Err()
}
