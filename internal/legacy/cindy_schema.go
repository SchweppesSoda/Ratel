package legacy

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"unicode/utf8"
)

// CindySchema binds the exact SQLite definitions, including implicit indexes
// and trigger bodies. Keep the original array-of-arrays digest without a
// marshal/decode cycle through untyped JSON.
type CindySchema struct {
	Definitions [][4]string
	Digest      string
}

func (s CindySchema) Packaged() bool {
	return s.Digest == "d721f9bb365956a5cdbf02e573d144171808e9ba632b291dbdb3f87ab3e21e69" || // 0176
		s.Digest == "177a2ed9a1b1b344cfd1f0a24e9ec1cb51985e7e1c1109becd0c95f3b60df1e6" // 0177
}

func ReadCindySchema(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (CindySchema, error) {
	var s CindySchema
	rows, err := db.QueryContext(ctx, "SELECT type,name,tbl_name,coalesce(sql,'') AS definition FROM sqlite_schema WHERE name NOT GLOB 'sqlite_stat[1-4]' ORDER BY type,name,tbl_name,definition")
	if err != nil {
		return s, err
	}
	defer rows.Close()
	var b bytes.Buffer
	b.WriteByte('[')
	for rows.Next() {
		var row [4]string
		if err = rows.Scan(&row[0], &row[1], &row[2], &row[3]); err != nil {
			return s, err
		}
		if len(s.Definitions) >= 1024 || b.Len() > 16<<20 {
			return s, errors.New("cindy_controller_schema_unqualified")
		}
		if len(s.Definitions) > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('[')
		for i, v := range row {
			if len(v) > 1<<20 || !utf8.ValidString(v) {
				return s, errors.New("cindy_controller_schema_unqualified")
			}
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(&b, v)
		}
		b.WriteByte(']')
		s.Definitions = append(s.Definitions, row)
	}
	if err = rows.Err(); err != nil {
		return s, err
	}
	b.WriteByte(']')
	s.Digest = hashBytes(b.Bytes())
	return s, nil
}
