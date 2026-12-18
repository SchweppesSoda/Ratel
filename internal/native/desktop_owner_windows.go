package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type desktopOwnerEvidence struct {
	home   string
	scopes map[string]string
}

// Desktop hashes JSON.stringify([userId, accountId]); current login is not
// historical ownership. Accept only the creator pair on the selected native row.
func desktopCreators(root string, ids []string) (desktopOwnerEvidence, error) {
	owners := desktopOwnerEvidence{root, map[string]string{}}
	path := filepath.Join(root, "state_5.sqlite")
	if _, err := observed(path, "file"); errors.Is(err, os.ErrNotExist) {
		return owners, nil
	}
	err := ReadOnlySQLite(root, path, func(ctx context.Context, tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('threads') WHERE name IN ('creator_user_id','creator_account_id')").Scan(&n); err != nil || n != 2 {
			return err
		}
		for _, id := range ids {
			var user, account sql.NullString
			err := tx.QueryRowContext(ctx, "SELECT creator_user_id,creator_account_id FROM threads WHERE id COLLATE BINARY=? GROUP BY id COLLATE BINARY HAVING count(*)=1 AND typeof(creator_user_id)='text' AND typeof(creator_account_id)='text'", id).Scan(&user, &account)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if user.String != "" && account.String != "" {
				owners.scopes[id] = "electron-owner-atoms:" + hash([]string{user.String, account.String})
			}
		}
		return nil
	})
	return owners, err
}

// UUIDs in local writable directory paths are not thread bindings.
func desktopPermissionFields(policy doc) bool {
	for k, v := range policy {
		switch k {
		case "approvalPolicy", "approvalsReviewer":
			if str(v) == "" {
				return false
			}
		case "activePermissionProfile":
			if v != nil {
				return false
			}
		case "sandboxPolicy":
		default:
			return false
		}
	}
	sandbox, ok := policy["sandboxPolicy"].(doc)
	if !ok || str(sandbox["type"]) != "workspaceWrite" || str(policy["approvalPolicy"]) == "" || str(policy["approvalsReviewer"]) == "" {
		return false
	}
	for k, v := range sandbox {
		switch k {
		case "type":
		case "excludeSlashTmp", "excludeTmpdirEnvVar", "networkAccess":
			if _, ok := v.(bool); !ok {
				return false
			}
		case "writableRoots":
			list, ok := v.([]any)
			if !ok {
				return false
			}
			for _, raw := range list {
				if hostfs.Local(str(raw)) == "" {
					return false
				}
			}
		default:
			return false
		}
	}
	return !desktopUUID.MatchString(str(policy["approvalPolicy"])) && !desktopUUID.MatchString(str(policy["approvalsReviewer"]))
}

// A candidate with no unique reciprocal local binding must survive any
// edit. The same check is used by the read-only ownership review.
func localClientBinding(atoms doc, id string) (string, bool) {
	bindings, _ := atoms["client-thread-bindings-v1"].(doc)
	reverse := "thread-client-id-v1:local%3A" + id
	raw, present := atoms[reverse]
	client := str(raw)
	alias, ok := strings.CutPrefix(client, "client-new-thread:")
	forward, inverse := 0, 0
	for _, v := range bindings {
		if strings.EqualFold(str(v), id) {
			forward++
		}
	}
	for k, v := range atoms {
		if !strings.HasPrefix(k, "thread-client-id-v1:") {
			continue
		}
		if strings.EqualFold(k, reverse) {
			if k != reverse {
				return "", true
			}
			present = true
		}
		if strings.EqualFold(str(v), client) {
			inverse++
		}
	}
	if !ok || !rolloutUUID.MatchString(alias) || str(bindings[client]) != id || forward != 1 || inverse != 1 {
		return "", present || forward > 0
	}
	return client, true
}

// Another generation may retain just one side of the binding. Check
// either direction, but never use an orphan to establish ownership.
func conflictingClientAlias(atoms doc, id, client string) bool {
	bindings, _ := atoms["client-thread-bindings-v1"].(doc)
	for k, v := range bindings {
		if strings.EqualFold(k, client) && (k != client || str(v) != id) {
			return true
		}
	}
	reverse := "thread-client-id-v1:local%3A" + id
	for k, v := range atoms {
		if strings.HasPrefix(k, "thread-client-id-v1:") && strings.EqualFold(str(v), client) && (k != reverse || str(v) != client) {
			return true
		}
	}
	return false
}

func editOwnedAtoms(scope string, atoms doc, owners map[string]string) int {
	bindings, _ := atoms["client-thread-bindings-v1"].(doc)
	count := 0
	for id, want := range owners {
		if scope != want {
			continue
		}
		reverse := "thread-client-id-v1:local%3A" + id
		client, _ := localClientBinding(atoms, id)
		if client == "" {
			continue
		}
		delete(bindings, client)
		delete(atoms, reverse)
		count += 2
		key := "thread-reference-capability:" + id
		if _, ok := atoms[key].(bool); ok {
			delete(atoms, key)
			count++
		}
		for _, k := range []string{"heartbeat-thread-permissions-by-id", "thread-descriptions-v1", "thread-user-activity-times-v1"} {
			m, _ := atoms[k].(doc)
			target := id
			if k == "thread-user-activity-times-v1" {
				target = canonical([]string{"local", id})
			}
			v, exists := m[target]
			if !exists {
				continue
			}
			switch k {
			case "heartbeat-thread-permissions-by-id":
				policy, ok := v.(doc)
				if !ok || !desktopPermissionFields(policy) {
					continue
				}
			case "thread-descriptions-v1":
				if _, ok := v.(string); !ok {
					continue
				}
			case "thread-user-activity-times-v1":
				if _, ok := v.(json.Number); !ok {
					continue
				}
			}
			delete(m, target)
			count++
		}
	}
	return count
}

// The history is keyed by its owning thread. UUIDs inside the editor document
// are user content. A project ID in a typed assignment identifies a project.
func editThreadSettings(fields doc, selected map[string]bool) int {
	count := 0
	history, _ := fields["prompt-history"].(doc)
	assignments, _ := fields["thread-project-assignments"].(doc)
	for id := range selected {
		if entries, ok := history[id].([]any); ok {
			valid := true
			for _, entry := range entries {
				item, ok := entry.(doc)
				if !ok || len(item) != 2 {
					valid = false
					break
				}
				_, markdown := item["markdown"].(string)
				switch item["document"].(type) {
				case string, doc:
				default:
					valid = false
				}
				if !markdown || !valid {
					valid = false
					break
				}
			}
			if valid {
				delete(history, id)
				count++
			}
		}
		if a, ok := assignments[id].(doc); ok && len(a) == 2 && a["projectKind"] == "local" && rolloutUUID.MatchString(str(a["projectId"])) {
			delete(assignments, id)
			count++
		}
	}
	return count
}

func editOwnerValue(scope string, fields doc, selected map[string]bool, owners desktopOwnerEvidence) int {
	name, suffix, ok := strings.Cut(strings.TrimPrefix(scope, "electron-owner-value:"), ":")
	if !ok || suffix == "" {
		return 0
	}
	owner := "electron-owner-atoms:" + suffix
	n := 0
	switch name {
	case "thread-writable-roots":
		for id := range selected {
			if owners.scopes[id] != owner {
				continue
			}
			roots, ok := fields[id].([]any)
			if !ok {
				continue
			}
			valid := true
			for _, path := range roots {
				if hostfs.Local(str(path)) == "" {
					valid = false
					break
				}
			}
			if valid {
				delete(fields, id)
				n++
			}
		}
	case "app-server-projects-migration-by-host":
		state, _ := fields["local:"+owners.home].(doc)
		list, ok := state["pendingThreadAssignmentIds"].([]any)
		if !ok || owners.home == "" {
			return 0
		}
		keep := make([]any, 0, len(list))
		for _, entry := range list {
			id := str(entry)
			if selected[id] && owners.scopes[id] == owner {
				n++
				continue
			}
			keep = append(keep, entry)
		}
		if n > 0 {
			state["pendingThreadAssignmentIds"] = keep
		}
	}
	return n
}

func ownerJSONImage(raw []byte, selected map[string]bool, owners desktopOwnerEvidence) ([]byte, int, error) {
	if _, err := parseDesktopJSON(raw); err != nil {
		return nil, 0, err
	}
	value, err := hostfs.DecodeJSON(raw)
	if err != nil {
		return nil, 0, err
	}
	root, ok := value.(doc)
	if !ok {
		return nil, 0, unproven
	}
	n := editThreadSettings(root, selected)
	if atoms, ok := root["electron-persisted-atom-state"].(doc); ok {
		n += editThreadSettings(atoms, selected)
	}
	for scope, v := range root {
		if strings.HasPrefix(scope, "electron-owner-value:") {
			fields, _ := v.(doc)
			n += editOwnerValue(scope, fields, selected, owners)
		}
		if strings.HasPrefix(scope, "electron-owner-atoms:") {
			atoms, _ := v.(doc)
			n += editOwnedAtoms(scope, atoms, owners.scopes)
		}
	}
	if n == 0 {
		return desktopJSONImage(raw, selected)
	}
	b, m, err := desktopJSONImage([]byte(canonical(root)), selected)
	return b, n + m, err
}
