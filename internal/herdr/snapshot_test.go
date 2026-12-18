package herdr

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestRustFingerprintVectors(t *testing.T) {
	var vectors struct {
		Snapshots []struct {
			Snapshot json.RawMessage
			SHA256   string
		}
		FloatBase map[string]json.RawMessage `json:"float_base"`
	}
	b, e := os.ReadFile("testdata/snapshots.json")
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &vectors); e != nil {
		t.Fatal(e)
	}
	for i, v := range vectors.Snapshots {
		got, e := Fingerprint(v.Snapshot)
		if e != nil || got != v.SHA256 {
			t.Fatalf("snapshot %d got %q %v want %v", i, got, e, v.SHA256)
		}
	}
	f, e := os.Open("testdata/floats.tsv")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	tested := 0
	for scan.Scan() {
		fields := strings.Fields(scan.Text())
		if len(fields) != 2 {
			t.Fatal("invalid oracle row")
		}
		bits, e := strconv.ParseUint(fields[0], 16, 32)
		if e != nil {
			t.Fatal(e)
		}
		n := float64(math.Float32frombits(uint32(bits)))
		raw := strconv.FormatFloat(n, 'g', -1, 64)
		if !strings.ContainsAny(raw, ".eE") {
			raw += ".0"
		}
		vectors.FloatBase["sidebar_section_split"] = json.RawMessage(raw)
		sample, e := json.Marshal(vectors.FloatBase)
		if e != nil {
			t.Fatal(e)
		}
		got, e := Fingerprint(sample)
		if e != nil || got != fields[1] {
			t.Fatalf("float %s (%s) got %s %v want %s", fields[0], raw, got, e, fields[1])
		}
		tested++
	}
	if e = scan.Err(); e != nil || tested != 2053 {
		t.Fatalf("oracle rows %d: %v", tested, e)
	}
}
func TestRejectUnqualifiedSnapshot(t *testing.T) {
	cases := []string{`{}`, `{"version":3,"workspaces":[],"selected":0}`, `{"version":3,"workspaces":{},"active":null,"selected":0}`, `{"version":3,"version":3,"workspaces":[],"active":null,"selected":0}`, `{"version":4,"workspaces":[],"active":null,"selected":0}`, `{"version":3,"workspaces":[],"active":null,"selected":-1}`, `{"version":3,"workspaces":[],"active":null,"selected":0,"collapsed_space_keys":["\ud801"]}`, `{"version":3,"workspaces":[],"active":null,"selected":0,"sidebar_section_split":1e39}`}
	tab := `{"version":3,"workspaces":[{"identity_cwd":"/test","tabs":[{"layout":%s,"panes":{"0":{"cwd":"/test"}},"zoomed":false}]}],"active":0,"selected":0}`
	cases = append(cases, fmt.Sprintf(tab, `{"Pane":1}`), fmt.Sprintf(tab, `{"Split":{"direction":"Vertical","ratio":0.5,"first":{"Pane":0},"second":{"Pane":0}}}`))
	for _, raw := range cases {
		if fingerprint, e := Fingerprint([]byte(raw)); e == nil || fingerprint != "" {
			t.Fatal("unqualified fingerprint", fingerprint, raw)
		}
	}
}
