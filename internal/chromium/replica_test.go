package chromium

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestReplicaCommitBoundaries(t *testing.T) {
	const log = "000003.log"
	snapshot := levelRecord([]byte("\x01\x1aleveldb.BytewiseComparator"))
	edit := levelRecord([]byte{2, 3, 9, 0, 3, 4, 4, 0})
	files := map[string][]byte{"CURRENT": []byte("MANIFEST-000002\n"), "MANIFEST-000002": append(snapshot, edit...), "LOCK": nil}
	write := func(seq uint64, n uint32, payload []byte) []byte {
		return levelRecord(append(binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint64(nil, seq), n), payload...))
	}
	put := []byte{1, 1, 'a', 1, 'b'}
	del := []byte{0, 1, 'a'}
	first := write(1, 1, put)
	files[log] = append(bytes.Clone(first), write(2, 1, del)...)
	if !ReplicaGeneration(files, false) || ReplicaGeneration(files, true) || SessionStorageBootstrap("fixture", files) {
		t.Fatal("comparator or storage role ignored")
	}
	for _, bad := range [][]byte{
		write(2, 1, put), write(1, 0, nil), write(1, 2, put), write(1, 1, append(bytes.Clone(put), 0)),
		write(1, 1, []byte{2, 1, 'a'}), write(1, 1, []byte{1, 128}), write(1, 1, []byte{1, 1, 'a', 255, 1}),
		append(bytes.Clone(first), write(3, 1, del)...), first[:len(first)-1], append(bytes.Clone(first), 1),
	} {
		files[log] = bad
		if ReplicaGeneration(files, false) {
			t.Fatal("broken sequence or batch admitted")
		}
	}
	files[log] = bytes.Clone(first)
	files[log][0] ^= 1
	if ReplicaGeneration(files, false) {
		t.Fatal("corrupt checksum")
	}
	files[log] = first
	delete(files, "LOCK")
	if ReplicaGeneration(files, false) {
		t.Fatal("missing lock")
	}
}
