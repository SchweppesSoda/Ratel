package orcarecords

import (
	"encoding/json"
	"errors"
	"path/filepath"
)

// ExecutorAuthority exposes only the fingerprint of the paired public key.
func ExecutorAuthority(f doc) (string, error) {
	root := text(f["profile"])
	const name = "orca-e2ee-keypair.json"
	frozen := asControllerDoc(asControllerDoc(f["files"])[filepath.Join(root, name)])
	observed, key, e := controllerFile(root, name, 8192, true)
	if e != nil || observed["sha256"] != frozen["sha256"] || compact([]any{observed["device"], json.Number(text(observed["file_id"]))}) != compact(frozen["identity"]) {
		return "", errors.New("orca_executor_key_changed")
	}
	return controllerKey(key["publicKeyB64"])
}
