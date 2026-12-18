package remote

import "testing"

func TestRootBindingPreservesPhysicalTraversal(t *testing.T) {
	for _, pair := range [][2]string{{"/before/../profile", "/profile"}, {`C:\other\..\profile`, `c:\profile`}, {"//alternate", "/alternate"}} {
		if sameRoot(pair[0], pair[1]) {
			t.Fatal("different remote roots folded", pair)
		}
	}
	if !sameRoot(`C:\Profiles\A`, "c:/profiles/A") || !sameRoot("/root/./project", "/root/project") {
		t.Fatal("matching remote roots rejected")
	}
}

func TestLocatorsRequireValidUTF16Escapes(t *testing.T) {
	for _, raw := range []string{`{"root":"\ud800"}`, `{"root":"\udc00"}`, `{"root":"\ud800\u0061"}`} {
		if _, e := decode([]byte(raw)); e == nil {
			t.Fatal("malformed locator", raw)
		}
	}
	for _, raw := range []string{`{"root":"\ud83d\ude00"}`, `{"root":"\\ud800"}`} {
		if _, e := decode([]byte(raw)); e != nil {
			t.Fatal(raw, e)
		}
	}
}
