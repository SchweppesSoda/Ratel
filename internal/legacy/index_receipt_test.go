package legacy

import (
	"strings"
	"testing"
)

func TestIndexReceiptMustMatchOriginalObservationUnderLock(t *testing.T) {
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
	if err := WithIndexReceipt(s.root, id, j.receipt, inspect); err != nil || seen != 1 {
		t.Fatal("original receipt did not verify", err, seen)
	}
	other := copyDoc(j.receipt)
	other["receipt_sha256"] = strings.Repeat("0", 64)
	if err := WithIndexReceipt(s.root, id, other, inspect); err == nil || seen != 1 {
		t.Fatal("unmatched receipt entered verification", err, seen)
	}
	if err := WithApprovedReceipt(s.root, id, text(j.receipt["plan_sha256"]), inspect); err != nil || seen != 2 {
		t.Fatal("original plan-only reader changed", err, seen)
	}
}
