package frontrecords

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// The creator key belongs to the chat. The signed-in account, the local
// profile name and an SDK filename are not substitutes for this value.
func officeOwner(key string) string {
	raw, ok := strings.CutPrefix(key, "v2:")
	if !ok || len(raw) > 4096 {
		return ""
	}
	value, err := hostfs.DecodeJSON([]byte(raw))
	fields := array(value)
	if err != nil || len(fields) != 4 || text(fields[0]) != "qwenwork-cn-prod" || strings.TrimSpace(text(fields[2])) == "" {
		return ""
	}
	switch fields[1] {
	case "personal":
		if fields[3] != nil {
			return ""
		}
	case "organization":
		if strings.TrimSpace(text(fields[3])) == "" {
			return ""
		}
	default:
		return ""
	}
	// JSON.stringify uses compact separators. Preserve spaces in identifiers.
	quoted := make([]string, 4)
	for i, v := range fields {
		quoted[i] = string(python(v, false))
	}
	if raw != "["+strings.Join(quoted, ",")+"]" {
		return ""
	}
	return sha([]byte(key))
}

// Mirror sdk-transcript-path-service's Windows UTF-16 sanitizer. Long paths
// carry a signed JS 32-bit DJB2 suffix and can also have a legacy alias.
func officeProjectName(cwd string) string {
	var b strings.Builder
	var h int32 = 5381
	units := utf16.Encode([]rune(cwd))
	for _, c := range units {
		h = h*33 ^ int32(c)
		if b.Len() == 200 {
			continue
		}
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteByte(byte(c))
		} else {
			b.WriteByte('-')
		}
	}
	if len(units) > 200 {
		n := int64(h)
		if n < 0 {
			n = -n
		}
		return b.String() + "-" + strconv.FormatInt(n, 36)
	}
	return b.String()
}

// The numbered migration pointer selects the identity store. At a shared
// startup the product disables identity isolation and uses sdk/app-data.
// A left-over identity directory alone cannot bind an app to a chat.
func officeAppRoot(profile, sdk, digest string) (string, error) {
	fail := errors.New("office_identity_layout_unverified")
	if len(digest) != 64 {
		return "", fail
	}
	flag := filepath.Join(profile, "identity-isolation.flag")
	b, e := ordinaryBytes(flag, 32)
	if e != nil || !officeJobID.Match(b) {
		return "", fail
	}
	sdk = filepath.Join(sdk, "v2", string(b))
	root := filepath.Join(sdk, "identities", digest)
	if hostfs.NewProbe().Entry(root).Status == "missing" {
		root = filepath.Join(sdk, "identities", officeShortKey(digest))
	}
	return filepath.Join(root, "qwapp", "app-data"), nil
}
