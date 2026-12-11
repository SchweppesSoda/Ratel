package magpiecompanion

import (
	"bytes"
	"compress/gzip"
	"io"
)

// Reuse the identities qualified by the complete ledger pass. Preserve
// whitespace and each retained record's original line ending, including
// the absence of a trailing newline.
func (s *selection) filterHistory(path string, raw []byte, compressed bool, field string) error {
	if compressed {
		z, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return err
		}
		raw, err = io.ReadAll(io.LimitReader(z, maxRewrite+1))
		end := z.Close()
		if err != nil || end != nil || len(raw) > maxRewrite {
			return fail("routing_gzip_invalid")
		}
	}
	kept := make([]byte, 0, len(raw))
	for len(raw) > 0 {
		n := bytes.IndexAny(raw, "\r\n")
		if n < 0 {
			n = len(raw)
		} else {
			n++
			if raw[n-1] == '\r' && n < len(raw) && raw[n] == '\n' {
				n++
			}
		}
		record := raw[:n]
		raw = raw[n:]
		if len(bytes.TrimSpace(record)) != 0 {
			v, err := decode(record)
			if err != nil {
				return err
			}
			row := asMap(v)
			k, err := rowKey(row, field)
			if err != nil {
				return err
			}
			if _, hit := s.keys[k]; hit || field == "conv" && s.routes[asString(row["id"])] {
				continue
			}
		}
		kept = append(kept, record...)
	}
	if compressed {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		if _, err := z.Write(kept); err != nil {
			return err
		}
		if err := z.Close(); err != nil {
			return err
		}
		kept = buf.Bytes()
	}
	s.changes[path] = kept
	return nil
}
