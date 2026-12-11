package records

import "testing"

func TestClaudeOrcaCursor(t *testing.T) {
	first := "{\"uuid\":\"a\",\"type\":\"user\",\"sessionId\":\"s\",\"cwd\":\"workspace\"}\n"
	second := "{\"uuid\":\"b\",\"type\":\"assistant\",\"sessionId\":\"s\",\"parentUuid\":\"a\"}\n"
	last := "{\"type\":\"last-prompt\",\"sessionId\":\"s\",\"leafUuid\":\"b\"}\n"
	for _, tt := range []struct {
		name, rows string
		cursors    []string
		valid      bool
	}{
		{"resume metadata", first + second + "{\"type\":\"mode\",\"mode\":\"normal\",\"sessionId\":\"s\"}\n", []string{"b"}, true},
		{"metadata with cursor", first + second + "{\"type\":\"mode\",\"mode\":\"normal\",\"sessionId\":\"s\",\"leafUuid\":\"other\"}\n", []string{"b"}, false},
		{"linear", first + second + last, []string{"a", "b"}, true},
		{"tail", first + second, []string{"a"}, false},
		{"branch", first + second + "{\"uuid\":\"c\",\"type\":\"assistant\",\"sessionId\":\"s\",\"parentUuid\":\"a\"}\n", []string{"c"}, false},
		{"metadata", first + last, []string{"a"}, false},
		{"different launch", "{\"uuid\":\"a\",\"type\":\"user\",\"sessionId\":\"s\",\"cwd\":\"other\"}\n", []string{"a"}, false},
		{"reversed", first + second, []string{"b", "a", "b"}, false},
		{"missing", first + second, []string{"unknown", "b"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkOrcaChain([]byte(tt.rows), "s", "workspace", tt.cursors); (err == nil) != tt.valid {
				t.Fatalf("unexpected cursor result: %v", err)
			}
		})
	}
}
