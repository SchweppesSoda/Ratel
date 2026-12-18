package skillmgr

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func discoveryFixture(t *testing.T) (options, string) {
	t.Helper()
	f := fixtureAt(t)
	f.configV3(t)
	path := filepath.Join(f.dir, "discovery.json")
	put(t, path, `{"entries":[]}`)
	o, _ := interrupted(t, f, document{"first": checkpoint(t, path, manifestCreate, "confirmed")})
	return o, path
}

func TestInterruptedDiscovery(t *testing.T) {
	o, path := discoveryFixture(t)
	q := call(t, "recover", o, 0)
	if q["status"] != "running" {
		t.Fatal(q)
	}
	raw, _ := os.ReadFile(path)
	corrupt := bytes.Replace(raw, []byte("entries"), []byte("Entries"), 1)
	if bytes.Equal(raw, corrupt) {
		t.Fatal("missing content")
	}
	st, _ := os.Stat(path)
	put(t, path, string(corrupt))
	_ = os.Chtimes(path, st.ModTime(), st.ModTime())
	blocked := call(t, "recover", o, 4)
	if blocked["status"] != "unknown" {
		t.Fatal(blocked)
	}
	call(t, "recover", with(with(o, "yes", "true"), "plan_id", textValue(q["planId"])), 3)
	seen, _ := os.ReadFile(path)
	if !bytes.Equal(seen, corrupt) {
		t.Fatal("recovery overwrote external content")
	}
}

func TestDiscoveryConfirmedRecovery(t *testing.T) {
	o, path := discoveryFixture(t)
	observed, e := discoveryIdentity(path)
	if e != nil {
		t.Fatal(e)
	}
	q := call(t, "recover", o, 0)
	if object(q["steps"].([]any)[0])["result"] != "completed" {
		t.Fatal(q)
	}
	recovered := call(t, "recover", with(with(o, "yes", "true"), "plan_id", textValue(q["planId"])), 0)
	if recovered["status"] != "reconciled" {
		t.Fatal(recovered)
	}
	final, e := discoveryIdentity(path)
	if e != nil || !same(final, observed) {
		t.Fatal("recovery replayed the approved manifest write")
	}
}
