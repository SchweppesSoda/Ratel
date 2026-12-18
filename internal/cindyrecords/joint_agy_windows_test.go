package cindyrecords

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestAgyProviderAliases(t *testing.T) {
	const namespaced = "acp-plugin:_ns__local__agy-acp:agy"
	const rootPlugin = "acp-plugin:_root__cindy-antigravity-acp:agy"
	o, path := cindyFixture(t)
	root := filepath.Dir(path)
	owned := filepath.Join(root, "cindy-owner.db")
	if err := os.Rename(path, owned); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", owned)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`ALTER TABLE sessions ADD provider_id TEXT;
		ALTER TABLE sessions ADD source TEXT;
		ALTER TABLE sessions ADD agent_device_id TEXT;
		ALTER TABLE sessions ADD remote_host_id TEXT;
		UPDATE sessions SET agent_kind='acp',source='desktop',provider_id=CASE id WHEN 'A' THEN ?1 ELSE ?2 END;
		INSERT INTO sessions (id,agent_kind,source,provider_id,sdk_session_id) VALUES
			('side','acp','side-chat',?2,'33333333-3333-4333-8333-333333333333'),
			('other','acp','desktop','acp-plugin:unrelated:agy',NULL);
		INSERT INTO sessions (id,agent_kind,source,provider_id,remote_host_id)
			VALUES ('remote','acp','desktop',?2,'ssh-host');
		INSERT INTO messages VALUES ('switch','side','agent_switch','{"fromAgentKind":"acp","fromSdkSessionId":"old"}',2,NULL);`, namespaced, rootPlugin)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	registryDir := filepath.Join(root, "owners", sum([]byte("owner"))[:20])
	if err := os.MkdirAll(registryDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(registryDir, "subscription-accounts.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	delete(o, "record_id")
	delete(o, "cindy_codex_home")
	o["cindy_db"], o["engine"] = []string{owned}, []string{"antigravity"}
	raw, code := Records(o)
	report := raw.(doc)
	if code != 0 || report["count"] != 3 || len(report["frontend_snapshots"].([]doc)) != 0 {
		t.Fatalf("inventory count %v, blockers %v", report["count"], report["blockers"])
	}
	want := map[string]string{"A": namespaced, "B": rootPlugin, "side": rootPlugin}
	for _, session := range report["frontend_sessions"].([]doc) {
		if _, ok := session["codex_home"]; ok {
			t.Fatal("plugin session attributed to the default Codex home")
		}
	}
	for _, row := range report["records"].([]doc) {
		id := str(row["record_id"])
		ref := row["references"].([]doc)[0]
		if ref["provider_id"] != want[id] || row["cleanup_eligible"] != false {
			t.Fatalf("unexpected plugin reference for %s: %v", id, ref)
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Fatal("missing plugin rows", want)
	}
	n := namespace{db: owned, root: root}
	for _, pair := range []struct{ id, native string }{{"A", threadA}, {"B", threadB}} {
		if _, err := jointImage(n, pair.id, pair.native, false, "antigravity"); err != nil {
			t.Fatal("desktop replica preview", pair.id, err)
		}
	}
	if _, err := jointImage(n, "side", "33333333-3333-4333-8333-333333333333", false, "antigravity"); err == nil {
		t.Fatal("side-chat admitted to the desktop writer")
	}
}

func TestAgyJointSelection(t *testing.T) {
	const sid = "10000000-0000-4000-8000-000000000001"
	selected := binding{id: "A", engine: "antigravity", host: "local", source: "desktop", handle: sid}
	keeper := binding{id: "B", engine: "antigravity", host: "local", handle: "20000000-0000-4000-8000-000000000002"}
	for _, ids := range [][]string{{"A"}, {"cindy:A", sid}} {
		got, members, err := agySelection([]binding{selected, keeper}, ids)
		if err != nil || got.id != "A" || len(members) != 1 || members[0] != sid {
			t.Fatalf("selection %v: %v, %v", ids, members, err)
		}
	}
	for _, extra := range []binding{
		{id: "A", boundary: "message", engine: "codex", handle: keeper.handle},
		{id: "B", engine: "antigravity", handle: sid},
		{id: "side", engine: "antigravity", source: "side-chat", host: "local", handle: sid},
		{id: "B", host: "ssh:example", foreign: sid},
		{id: "B", boundary: "message", handle: sid},
	} {
		if _, _, err := agySelection([]binding{selected, extra}, []string{"A"}); err == nil {
			t.Fatalf("accepted protective reference %+v", extra)
		}
	}
	for _, ids := range [][]string{{sid}, {"A", "B"}, {"A", keeper.handle.(string)}} {
		if _, _, err := agySelection([]binding{selected, keeper}, ids); err == nil {
			t.Fatalf("accepted conflicting selection %v", ids)
		}
	}
	selected.source = "side-chat"
	if _, _, err := agySelection([]binding{selected}, []string{"A"}); err == nil {
		t.Fatal("selected side-chat for desktop cleanup")
	}
}
