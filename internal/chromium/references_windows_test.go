package chromium

import (
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"math/bits"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func sessionSample(t testing.TB, root string) string {
	t.Helper()
	dir, err := os.MkdirTemp(root, "session-")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"CURRENT":         "4d414e49464553542d3030303030320a",
		"MANIFEST-000002": "56f9b8f81c0001011a6c6576656c64622e4279746577697365436f6d70617261746f72a49c8bbe0800010203090003040400",
		"000003.log":      "f9be6a2b170001010000000000000001000000010776657273696f6e0131",
	} {
		raw, err := hex.DecodeString(data)
		if err != nil || os.WriteFile(filepath.Join(dir, name), raw, 0600) != nil {
			t.Fatal("session sample", err)
		}
	}
	return dir
}

func BenchmarkThreeReferenceStores(b *testing.B) {
	c := Endpoints{Node: os.Getenv("LARJ_NODE"), Temporary: b.TempDir()}
	if c.Node == "" {
		b.Skip("set LARJ_NODE to exercise private copies")
	}
	ids := []string{"acefac2a-336a-45d3-b7c4-f5b46b6de327"}
	root := b.TempDir()
	sources := []string{sessionSample(b, root), sessionSample(b, root), sessionSample(b, root)}
	for b.Loop() {
		r, err := OpenReferences(c, root, ids)
		if err != nil {
			b.Fatal(err)
		}
		for _, source := range sources {
			got, err := r.WebStorage(source, true)
			if err != nil || got.Counts["metadata"] != 1 {
				b.Fatal(got, err)
			}
		}
		if err := r.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestReferenceLifetime(t *testing.T) {
	c := Endpoints{Node: os.Getenv("LARJ_NODE"), Temporary: t.TempDir()}
	if c.Node == "" {
		t.Skip("set LARJ_NODE to test private helpers")
	}
	source := sessionSample(t, t.TempDir())
	before, err := snapshot(source, "")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"acefac2a-336a-45d3-b7c4-f5b46b6de327"}
	r, err := OpenReferences(c, source, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, path := range []string{r.node, filepath.Join(r.dir, "idb_references.cjs"), filepath.Join(r.dir, "idb_metadata.cjs"), r.dir} {
		if os.Rename(path, path+".moved") == nil || os.WriteFile(path, nil, 0600) == nil {
			t.Fatal("private helper was replaceable")
		}
	}
	if _, err := r.WebStorage(sessionSample(t, t.TempDir()), true); err == nil {
		t.Fatal("reader escaped profile")
	}
	var prior string
	for i := 0; i < 2; i++ {
		got, err := r.WebStorage(source, true)
		if err != nil || got.Counts["metadata"] != 1 || !digestPattern.MatchString(got.SourceDigest) || i > 0 && prior != got.SourceDigest {
			t.Fatal("fresh copy", got, err)
		}
		prior = got.SourceDigest
	}
	if err := equalsSource(source, before); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(source, "000003.log")
	if err := os.Rename(log, filepath.Join(t.TempDir(), "old")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(sessionSample(t, t.TempDir()), "000003.log"))
	if err != nil || os.WriteFile(log, raw, 0600) != nil {
		t.Fatal("replacement failed")
	}
	if got, err := r.WebStorage(source, true); err != nil || got.SourceDigest == prior || got.Counts["metadata"] != 1 {
		t.Fatal("same-content replacement missed", err)
	}
	if err := os.WriteFile(log, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.WebStorage(source, true); err == nil {
		t.Fatal("stale successful result")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.WebStorage(source, true); err == nil {
		t.Fatal("use after close")
	}
	if files, err := os.ReadDir(c.Temporary); err != nil || len(files) != 0 {
		t.Fatal("private copies retained", err)
	}
}

func TestIndexedDBReferencesRequiresExplicitRuntime(t *testing.T) {
	for _, node := range []string{"", "node.exe", filepath.Join(t.TempDir(), "client.exe")} {
		if _, err := OpenReferences(Endpoints{Node: node, Temporary: t.TempDir()}, t.TempDir(), []string{"a"}); err != errLayout {
			t.Fatal(node, err)
		}
	}
}

func TestIndexedDBReferencesMetadata(t *testing.T) {
	node := os.Getenv("LARJ_NODE")
	if node == "" {
		t.Skip("set LARJ_NODE to test optional structured metadata")
	}
	if !filepath.IsAbs(node) || !strings.EqualFold(filepath.Base(node), "node.exe") {
		t.Fatal("invalid LARJ_NODE")
	}
	helper, err := openHelper(Endpoints{Node: node, Temporary: t.TempDir()}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer helper.Close()
	dir, exe := helper.dir, helper.node
	fixture, err := os.ReadFile("testdata/idb_metadata_test.cjs")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "metadata_test.cjs"), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = launch(dir, exe, []string{"metadata_test.cjs"}, nil, ""); err != nil {
		t.Fatal(err)
	}
}

// Produce a minimal idb_cmp1 manifest and log without starting Electron.
func TestIndexedDBReferencesPrivateCopy(t *testing.T) {
	node := os.Getenv("LARJ_NODE")
	if node == "" {
		t.Skip("set LARJ_NODE to test the optional Node helper")
	}
	c := Endpoints{Node: node, Temporary: t.TempDir()}
	source := t.TempDir()
	const live = "acefac2a-336a-45d3-b7c4-f5b46b6de327"
	const stale = "bcab0294-8396-4222-8aa6-869625c56ea7"
	const secondary = "d0c9684a-2ed5-4dff-bbcb-e8b6a091d178"
	const unselected = "e3f5bbae-4db7-4c09-844f-c111b67d8ebf"
	record := func(body []byte) []byte {
		buf := append(make([]byte, 7), body...)
		buf[6] = 1
		crc := crc32.Checksum(buf[6:], crc32.MakeTable(crc32.Castagnoli))
		binary.LittleEndian.PutUint32(buf, bits.RotateLeft32(crc, 17)+0xa282ead8)
		binary.LittleEndian.PutUint16(buf[4:], uint16(len(body)))
		return buf
	}
	write := func(name string, raw []byte) {
		if err := os.WriteFile(filepath.Join(source, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("CURRENT", []byte("MANIFEST-000001\n"))
	write("MANIFEST-000001", record([]byte("\x01\x08idb_cmp1\x02\x02\x03\x03\x04\x00")))
	text := func(s string) []byte {
		b := []byte{1, byte(len(s))}
		for _, v := range []byte(s) {
			b = append(b, 0, v)
		}
		return b
	}
	batch := make([]byte, 12)
	batch[0] = 1
	entry := func(kind, index byte, suffix []byte) {
		batch[8]++
		batch = append(batch, kind, byte(4+len(suffix)), 0, 1, 1, index)
		batch = append(batch, suffix...)
		if kind == 1 {
			batch = append(batch, byte(len(stale)))
			batch = append(batch, stale...)
		}
	}
	entry(1, 1, text(stale))
	entry(0, 1, text(stale))
	entry(1, 1, append([]byte{4, 2, 6, 1, 42}, text(strings.ToUpper(live))...))
	entry(1, 1, text(unselected))
	entry(1, 30, append(append(text("field"), 1), text(secondary)...))
	entry(1, 3, text("blob"))
	log := record(batch)
	write("000002.log", log)
	before, err := snapshot(source, "")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{live, stale, secondary}
	r, err := OpenReferences(c, source, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := r.IndexedDB(source)
	if !digestPattern.MatchString(got.SourceDigest) {
		t.Fatal("missing local source digest", err)
	}
	want := ReferenceEvidence{SourceDigest: got.SourceDigest, Counts: map[string]int{}, Records: 2, Blobs: 1, Binary: 1, Matches: []string{live, secondary}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(err, got)
	}
	if err = equalsSource(source, before); err != nil {
		t.Fatal(err)
	}
	manifest := "MANIFEST-000001"
	write(manifest, record([]byte("\x01\x08idb_cmp1\x02\x02\x03\x03\x04\x01")))
	if equalsSource(source, before) == nil {
		t.Fatal("manifest drift accepted")
	}
	write(manifest, record([]byte("\x01\x08idb_cmp1\x02\x02\x03\x03\x04\x00")))
	log[0] ^= 1
	write("000002.log", log)
	if _, err = r.IndexedDB(source); err == nil {
		t.Fatal("bad checksum accepted")
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(c.Temporary); err != nil || len(left) != 0 {
		t.Fatal("private copy retained", left, err)
	}
}
