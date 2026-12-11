package chromium

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const officeProtocol = "larj.office-leveldb-helper.v1"

type officeEdit struct {
	Key        string     `json:"key_sha256"`
	Before     string     `json:"before_sha256"`
	After      *string    `json:"after_sha256"`
	MetaKey    string     `json:"metadata_key_sha256"`
	BeforeMeta string     `json:"before_metadata_sha256"`
	AfterMeta  string     `json:"after_metadata_sha256"`
	Pairs      [][]string `json:"pairs"`
}
type officeView struct {
	Protocol    string              `json:"schema_version"`
	Fingerprint string              `json:"fingerprint"`
	Before      string              `json:"logical_before_sha256"`
	After       string              `json:"logical_after_sha256"`
	Count       map[string]int      `json:"count"`
	DraftKeys   []map[string]string `json:"draft_keys"`
	Edits       []officeEdit        `json:"edits"`
}

func (v officeView) check() error {
	if v.Protocol != officeProtocol || !digestPattern.MatchString(v.Fingerprint) || !digestPattern.MatchString(v.Before) || !digestPattern.MatchString(v.After) || len(v.Count) != 3 {
		return errLayout
	}
	for _, k := range []string{"draft_maps", "removed_pairs", "keys"} {
		n, ok := v.Count[k]
		if !ok || n < 0 || n > 20000 {
			return errLayout
		}
	}
	if len(v.DraftKeys) != v.Count["draft_maps"] || len(v.Edits) > len(v.DraftKeys) {
		return errLayout
	}
	seen := map[string]bool{}
	for _, fields := range v.DraftKeys {
		if len(fields) != 4 {
			return errLayout
		}
		for _, k := range []string{"key_sha256", "value_sha256", "metadata_key_sha256", "metadata_sha256"} {
			if !digestPattern.MatchString(fields[k]) {
				return errLayout
			}
		}
		k := fields["key_sha256"]
		if seen[k] {
			return errLayout
		}
		seen[k] = true
	}
	total := 0
	for _, edit := range v.Edits {
		if !seen[edit.Key] || len(edit.Pairs) == 0 || (edit.After != nil && !digestPattern.MatchString(*edit.After)) {
			return errLayout
		}
		delete(seen, edit.Key)
		for _, v := range []string{edit.Key, edit.Before, edit.MetaKey, edit.BeforeMeta, edit.AfterMeta} {
			if !digestPattern.MatchString(v) {
				return errLayout
			}
		}
		for _, pair := range edit.Pairs {
			if len(pair) < 1 || len(pair) > 2 {
				return errLayout
			}
			for _, id := range pair {
				if !idPattern.MatchString(id) {
					return errLayout
				}
			}
		}
		total += len(edit.Pairs)
	}
	if total != v.Count["removed_pairs"] {
		return errLayout
	}
	return nil
}
func copyNode(dir, node string) (string, error) {
	private := filepath.Join(dir, filepath.Base(node))
	_, e := ordinary(node, private, 512<<20)
	if e != nil {
		return "", e
	}
	if e = os.Chmod(private, 0700); e != nil {
		return "", e
	}
	_, e = qualifyNode(dir, private)
	return private, e
}

// OfficeDrafts verifies the restricted office Chromium projection, optionally
// exercising the reviewed transaction and a cold reopen on its own copy.
// It accepts a frozen explicit LevelDB directory and never opens that source.
func OfficeDrafts(c Endpoints, source string, chatIDs, subIDs []string, rehearse bool) (Receipt, error) {
	var receipt Receipt
	chats, e := selected(chatIDs, true)
	if e != nil {
		return receipt, e
	}
	children, e := selected(subIDs, false)
	if e != nil {
		return receipt, e
	}
	temp, e := privateTemp(c, source)
	if e != nil {
		return receipt, e
	}
	defer os.RemoveAll(temp)
	node, e := copyNode(temp, c.Node)
	if e != nil {
		return receipt, e
	}
	files, e := fixed[map[string]member]("level-code.json")
	if e != nil {
		return receipt, e
	}
	level := filepath.Join(temp, "runtime")
	if e = copyRuntime(filepath.Join(c.LevelRuntime, "node_modules"), filepath.Join(level, "node_modules"), files); e != nil {
		return receipt, e
	}
	dest := filepath.Join(temp, "leveldb")
	before, e := snapshot(source, dest)
	if e != nil {
		return receipt, e
	}
	if e = equalsSource(source, before); e != nil {
		return receipt, e
	}
	args := []string{filepath.Join(temp, "office_drafts.cjs")}
	request := map[string]any{"schema_version": officeProtocol, "operation": "inspect-copy", "path": dest, "chat_ids": chats, "sub_chat_ids": children, "origins": []string{"file://"}}
	view := func() (officeView, error) {
		var v officeView
		if e := invoke(temp, node, args, request, level, &v); e != nil {
			return v, e
		}
		return v, v.check()
	}
	initial, e := view()
	if e != nil {
		return receipt, e
	}
	receipt = Receipt{BeforeSHA256: initial.Before, ExpectedAfterSHA256: initial.After, Selected: initial.Count["removed_pairs"], Records: initial.Count["keys"]}
	if rehearse {
		type authorization struct {
			Key   string  `json:"key"`
			After *string `json:"after"`
			Meta  string  `json:"meta"`
		}
		items := []authorization{}
		for _, v := range initial.Edits {
			items = append(items, authorization{v.Key, v.After, v.AfterMeta})
		}
		raw, e := json.Marshal(items)
		if e != nil {
			return Receipt{}, e
		}
		digest := sha256.Sum256(raw)
		request["operation"] = "apply"
		request["authorized_before_sha256"] = initial.Fingerprint
		request["authorized_after_sha256"] = hex.EncodeToString(digest[:])
		var completed struct {
			Protocol  string `json:"schema_version"`
			Status    string `json:"status"`
			Started   bool   `json:"mutation_started"`
			Removed   *int   `json:"removed_pairs"`
			Remaining *int   `json:"remaining_pairs"`
		}
		e = invoke(temp, node, args, request, level, &completed)
		if e != nil {
			return Receipt{}, e
		}
		if completed.Protocol != officeProtocol || completed.Status != "verified" || !completed.Started || completed.Removed == nil || *completed.Removed != receipt.Selected || completed.Remaining == nil || *completed.Remaining != 0 {
			return Receipt{}, errors.New("private LevelDB transaction unverified")
		}
		request["operation"] = "inspect-copy"
		delete(request, "authorized_before_sha256")
		delete(request, "authorized_after_sha256")
		cold, e := view()
		if e != nil {
			return Receipt{}, e
		}
		if cold.Before != initial.After || cold.Count["removed_pairs"] != 0 {
			return Receipt{}, errors.New("private LevelDB reopen changed records")
		}
		receipt.PrivateCopyVerified = true
	}
	if e = equalsSource(source, before); e != nil {
		return Receipt{}, e
	}
	return receipt, nil
}
