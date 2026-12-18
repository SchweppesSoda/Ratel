package magpiecompanion

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestMagpieJointBinaryCache(t *testing.T) {
	// One parser and two independently length-prefixed rows in the
	// on-disk format observed with the portable Windows product.
	header := []byte("MGPSC\x01\x1e\x0b28800/28800\x01\x05codex\x06\x01")
	selected := "rollout-2026-12-09T08-45-00-17cd623f-4364-4d7b-bdc3-31aa0261872a.jsonl"
	kept := "rollout-2026-12-09T08-45-00-12341111-1111-1111-1111-111122223333.jsonl"
	frame := func(path string) []byte {
		b := binary.AppendUvarint(nil, uint64(len(path)))
		b = append(b, path...)
		payload := append([]byte("\x03\x05codex"), make([]byte, 65)...)
		b = binary.AppendUvarint(b, uint64(len(payload)+1))
		return append(b, payload...)
	}
	raw := bytes.Join([][]byte{header, {2}, frame(selected), frame(kept)}, nil)
	index, err := ReadSummary(raw)
	if err != nil || len(index.Files) != 2 || asMap(index.Files[selected])["id"] != "17cd623f-4364-4d7b-bdc3-31aa0261872a" {
		t.Fatal("binary index", err)
	}
	// A parsed row carries its own identity. A matching filename alone
	// may never promote a different cached session into the deletion.
	active := append([]byte("\x23\x05codex"), make([]byte, 36)...)
	active = append(active, 36)
	active = append(active, "12341111-1111-1111-1111-111122223333"...)
	active = append(active, make([]byte, 17)...)
	record := bytes.Join([][]byte{header, {1, byte(len(selected))}, []byte(selected), {byte(len(active) + 1)}, active}, nil)
	if _, err = ReadSummary(record); err == nil {
		t.Fatal("mismatched cached ID accepted")
	}
	copy(record[len(record)-53:], "17cd623f-4364-4d7b-bdc3-31aa0261872a")
	if _, err = ReadSummary(record); err != nil {
		t.Fatal(err)
	}
	delete(index.Files, selected)
	data, err := index.encode()
	if err != nil || !bytes.Equal(data, bytes.Join([][]byte{header, {1}, frame(kept)}, nil)) {
		t.Fatal("retained frame changed", err)
	}
	for _, bad := range [][]byte{raw[:len(raw)-1], append(bytes.Clone(raw), 0), bytes.Join([][]byte{header, {2}, frame(selected), frame(selected)}, nil), bytes.Replace(raw, []byte("MGPSC\x01"), []byte("MGPSC\x02"), 1)} {
		if _, err = ReadSummary(bad); err == nil {
			t.Fatal("invalid MGPSC accepted")
		}
	}
}
