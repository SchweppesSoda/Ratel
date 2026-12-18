package cindyrecords

import (
	"slices"
	"testing"
)

func TestPiJointOrphanSelectors(t *testing.T) {
	refs := []binding{{id: "front-a", host: "local", status: "deleted"}, {id: "front-b", host: "local", handle: "b.jsonl"}}
	rows := map[string]doc{"a.jsonl": {"record_id": "uuid-a"}, "b.jsonl": {"record_id": "uuid-b"}}
	for _, tc := range []struct{ ids, refs, files []string }{
		{nil, nil, []string{"a.jsonl"}},
		{[]string{"uuid-a"}, nil, []string{"a.jsonl"}},
		{[]string{"front-a", "uuid-a"}, []string{"front-a"}, []string{"a.jsonl"}},
		{[]string{"uuid-b"}, []string{"b.jsonl"}, nil},
	} {
		got, files, err := piSelectors(refs, tc.ids, rows)
		if err != nil || !slices.Equal(got, tc.refs) || !slices.Equal(files, tc.files) {
			t.Fatalf("%v: %v %v %v", tc.ids, got, files, err)
		}
	}
	if _, _, err := piSelectors(refs, []string{"uuid-"}, rows); err == nil {
		t.Fatal("ambiguous header selection accepted")
	}
}
