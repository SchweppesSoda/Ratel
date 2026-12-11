package cindyrecords

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCindyTestJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func ownerTestStore(t *testing.T) (options, namespace, string) {
	t.Helper()
	o, path := cindyFixture(t)
	n := namespace{db: filepath.Join(filepath.Dir(path), "cindy-owner.db"), root: filepath.Dir(path), home: last(o, "cindy_codex_home")}
	if err := os.Rename(path, n.db); err != nil {
		t.Fatal(err)
	}
	o["cindy_db"] = []string{n.db}
	registry := filepath.Join(n.root, "owners", cindyOwnerDigest(n)[:20], "subscription-accounts.json")
	return o, n, registry
}

func TestCindyHistoricalAccountDirectories(t *testing.T) {
	_, n, registry := ownerTestStore(t)
	owner := cindyOwnerDigest(n)
	account := "cindy-" + owner[:12] + "-" + threadB
	linked := filepath.Join(n.root, "linked-login")
	removed := filepath.Join(n.root, "removed-history")
	entry := doc{"providerId": "openai", "accountId": account}
	anthropic := doc{"providerId": "anthropic", "accountId": account}
	link := doc{"directory": linked, "identity": "test-user", "accountKey": strings.Repeat("a", 64)}
	for _, test := range []struct {
		name, provider string
		pool, bindings doc
		want           string
	}{
		{"old-codex-home", "openai", doc{"accounts": []doc{}, "legacyCodexAccounts": doc{"legacy-provider": account}}, doc{"openai:native:" + threadA: entry}, filepath.Join(n.root, "codex-accounts", owner, "legacy-provider")},
		{"linked-codex-precedes-alias", "openai", doc{"accounts": []doc{{"id": account, "linkedLogin": link}}, "legacyCodexAccounts": doc{"old": account}}, doc{"openai:native:" + threadA: entry}, linked},
		{"removed-claude-root", "anthropic", doc{"accounts": []doc{}, "removedClaudeHistoryDirectories": doc{account: removed}}, doc{"native:" + threadA: anthropic}, removed},
		{"linked-claude-precedes-removed", "anthropic", doc{"accounts": []doc{{"id": account, "linkedLogin": link}}, "removedClaudeHistoryDirectories": doc{account: removed}}, doc{"anthropic:native:" + threadA: anthropic}, linked},
		{"conflicting-historical-bindings", "openai", doc{"accounts": []doc{}}, doc{"openai:native:" + threadA: entry, "native:" + threadA: doc{"providerId": "openai", "accountId": "default"}}, ""},
		{"ambiguous-legacy-alias", "openai", doc{"accounts": []doc{}, "legacyCodexAccounts": doc{"one": account, "two": account}}, doc{"openai:native:" + threadA: entry}, ""},
		{"pool-without-accounts", "openai", doc{"legacyCodexAccounts": doc{"old": account}}, doc{"openai:native:" + threadA: entry}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			writeCindyTestJSON(t, registry, doc{"pools": doc{test.provider: test.pool}, "bindings": test.bindings})
			homes, witness, err := subscriptionHomes(n, test.provider)
			if test.want == "" {
				if err == nil {
					t.Fatal("ambiguous or unqualified history accepted")
				}
				return
			}
			if err != nil || homes[threadA] != test.want || witness["sha256"] == nil {
				t.Fatalf("history directory %q, expected %q: %v", homes[threadA], test.want, err)
			}
		})
	}
}

func TestCindySubscriptionEvidenceLimits(t *testing.T) {
	_, n, path := ownerTestStore(t)
	owner := cindyOwnerDigest(n)
	defaultBinding := doc{"openai:native:" + threadA: doc{"providerId": "openai", "accountId": "default"}}
	writeCindyTestJSON(t, path, doc{"bindings": defaultBinding})
	homes, _, err := cindyAccounts(n)
	if err != nil || cindyHomeMatches(homes, threadA, n.home) {
		t.Fatal("an absent pool must leave a default native binding unresolved", err)
	}
	writeCindyTestJSON(t, path, doc{"bindings": doc{"openai:native:" + threadA: doc{"providerId": "openai", "accountId": "cindy-" + sum([]byte("other"))[:12] + "-" + threadA}}})
	if _, _, err = cindyAccounts(n); err == nil {
		t.Fatal("accepted a different owner's account")
	}
	rows := make([]doc, 33)
	for i := range rows {
		rows[i] = doc{"id": "default"}
	}
	writeCindyTestJSON(t, path, doc{"bindings": defaultBinding, "pools": doc{"openai": doc{"accounts": rows}}})
	if _, _, err = cindyAccounts(n); err == nil || err.Error() != "cindy_joint_account_registry_unqualified" {
		t.Fatal("pool over the product limit", err)
	}
	account := "cindy-" + owner[:12] + "-" + threadB
	key := strings.Repeat("d", 64)
	link := doc{"directory": n.home, "identity": "fixture-login", "accountKey": key}
	writeCindyTestJSON(t, path, doc{"bindings": doc{"openai:native:" + threadA: doc{"providerId": "openai", "accountId": account}}, "pools": doc{"openai": doc{"accounts": []doc{{"id": account, "linkedLogin": link}}}}})
	homes, evidence, err := cindyAccounts(n)
	if err != nil || !cindyHomeMatches(homes, threadA, n.home) {
		t.Fatal("linked directory not qualified", err)
	}
	raw, err := json.Marshal(evidence)
	if err != nil || strings.Contains(string(raw), "fixture-login") || strings.Contains(string(raw), key) {
		t.Fatal("registry evidence contains login metadata")
	}
}
