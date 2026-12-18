package legacy

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiptMustMatchOriginalObservationUnderLock(t *testing.T) {
	s := fixture(t)
	const id = "purge-frozen-receipt"
	journalFixture(t, s, id, "complete")
	plan, rc := callState(t, s, "cleanup", nil)
	if rc != 0 {
		t.Fatal(rc, plan)
	}
	applied, rc := callState(t, s, "cleanup", map[string][]string{"apply": {"true"}, "plan_sha256": {text(plan["plan_sha256"])}})
	if rc != 0 || applied["modified"] != true {
		t.Fatal(rc, applied)
	}
	j, err := s.loadBatch(id)
	if err != nil || j.receipt == nil {
		t.Fatal("expected compact receipt", err)
	}
	seen := 0
	inspect := func() error { seen++; return nil }
	if err := WithApprovedReceipt(s.root, id, text(j.receipt["plan_sha256"]), j.receipt, inspect); err != nil || seen != 1 {
		t.Fatal("original receipt did not verify", err, seen)
	}
	other := copyDoc(j.receipt)
	other["receipt_sha256"] = strings.Repeat("0", 64)
	if err := WithApprovedReceipt(s.root, id, text(j.receipt["plan_sha256"]), other, inspect); err == nil || seen != 1 {
		t.Fatal("unmatched receipt entered verification", err, seen)
	}
	if err := WithApprovedReceipt(s.root, id, strings.Repeat("0", 64), j.receipt, inspect); err == nil || seen != 1 {
		t.Fatal("wrong plan entered verification", err, seen)
	}
	other = copyDoc(j.receipt)
	other["counts"] = doc{"action_count": 2}
	writeDoc(t, filepath.Join(s.operations, id, "receipt.json"), bind(t, other, "receipt_sha256"))
	if _, err = s.loadBatch(id); err != nil {
		t.Fatal("replacement must be internally valid", err)
	}
	if err := WithApprovedReceipt(s.root, id, text(j.receipt["plan_sha256"]), j.receipt, inspect); err == nil || seen != 1 {
		t.Fatal("verification used a different receipt for the same approved plan", err, seen)
	}
	if err := WithApprovedReceipt(s.root, id, text(j.receipt["plan_sha256"]), other, inspect); err != nil || seen != 2 {
		t.Fatal("freshly observed receipt did not verify", err, seen)
	}
}
