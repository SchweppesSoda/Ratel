package frontrecords

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOfficeHistoricalCreatorAndBusinessRoot(t *testing.T) {
	user := `v2:["qwenwork-cn-prod","personal","subject",null]`
	org := `v2:["qwenwork-cn-prod","organization","subject","org"]`
	if officeOwner(user) != sha([]byte(user)) || officeOwner(org) == officeOwner(user) {
		t.Fatal("different historical accounts merged")
	}
	for _, bad := range []string{"", "subject", "v2:null", `v2:["qwenwork-cn-prod","personal","subject","org"]`, `v2:["qwenwork-cn-prod","organization","subject",null]`, `v2:["qwenwork-cn-prod", "personal","subject",null]`, `v2:["qwenwork-global-prod","personal","subject",null]`} {
		if officeOwner(bad) != "" {
			t.Fatalf("unsupported creator %s", bad)
		}
	}
	profile, sdk := t.TempDir(), t.TempDir()
	key := officeOwner(org)
	assert := func(want string) {
		t.Helper()
		got, err := officeAppRoot(profile, sdk, key)
		if err != nil || got != filepath.Join(want, "qwapp", "app-data") {
			t.Fatalf("wrong application root %s / %v", got, err)
		}
	}
	flag := filepath.Join(profile, "identity-isolation.flag")
	if _, e := officeAppRoot(profile, sdk, key); e == nil {
		t.Fatal("shared startup has no isolated owner")
	}
	if e := os.WriteFile(flag, []byte("3"), 0600); e != nil {
		t.Fatal(e)
	}
	job := filepath.Join(sdk, "v2", "3", "identities")
	assert(filepath.Join(job, officeShortKey(key)))
	if e := os.MkdirAll(filepath.Join(job, key), 0700); e != nil {
		t.Fatal(e)
	}
	assert(filepath.Join(job, key))
	for _, value := range []string{"03", "0", "3\n", "3/../other"} {
		if e := os.WriteFile(flag, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := officeAppRoot(profile, sdk, key); e == nil {
			t.Fatal("invalid migration pointer")
		}
	}
}

func TestOfficeSDKProjectNameUsesUTF16(t *testing.T) {
	if got := officeProjectName("D:/同名/🚀-a"); got != "D--------a" {
		t.Fatal(got)
	}
}
