package frontrecords

import (
	"context"
	"database/sql"
	"errors"
	"math/big"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

var errOfficeApp = errors.New("office_app_bindings_unverified")

// Legacy approvals bind the selected rows in agents.db. The per-app database
// was outside that approval and cannot be reconstructed from a child receipt.
func officeOriginalChats(root, path string, bound doc) (string, map[string]string, error) {
	ids, _ := bound["chat_ids"].([]any)
	if len(ids) == 0 || len(ids) > 20000 {
		return "", nil, errOfficeApp
	}
	chats := map[string]string{}
	for _, v := range ids {
		id := text(v)
		if !officeID.MatchString(id) || chats[id] != "" {
			return "", nil, errOfficeApp
		}
		chats[id] = "absent"
	}
	digest, err := qualifiedLogicalDigest(root, path, func(ctx context.Context, tx *sql.Tx) error {
		if err := officeDDL(ctx, tx); err != nil {
			return err
		}
		return query(ctx, tx, "SELECT id, deleted_at FROM chats", func(row doc) error {
			id := text(row["id"])
			if _, selected := chats[id]; selected {
				chats[id] = "present"
				if row["deleted_at"] != nil {
					chats[id] = "marked_deleted"
				}
			}
			return nil
		})
	})
	return digest, chats, err
}

// The desktop commits chats.deleted_at before its separate per-app transaction.
// A physical match is evidence for a preview, never proof of account ownership.
func observeOfficeApps(sdk string, scopes []doc) error {
	// A single app directory may be visible from two physical chat databases.
	// Keep each qualified row and only project its matching chat and sub-chat.
	locations := map[string]map[string][]doc{}
	for _, row := range scopes {
		dirs, _ := row["app_data_candidates"].([]string)
		for _, dir := range dirs {
			if locations[dir] == nil {
				locations[dir] = map[string][]doc{}
			}
			id := text(row["record_id"])
			locations[dir][id] = append(locations[dir][id], row)
		}
	}
	if len(locations) == 0 || hostfs.NewProbe().Inspect(sdk, "Office SDK", "dir").Status == "missing" {
		return nil
	}
	sdkID, ok := fileIdentity(sdk, "dir")
	if !ok || len(locations) > 256 {
		return errOfficeApp
	}
	for _, row := range scopes {
		if row["app_data_candidates"] != nil {
			row["sdk_root_identity"] = sdkID
			row["app_bindings"] = []doc{}
		}
	}
	appFiles := 0
	for _, dir := range sorted(locations) {
		probe := hostfs.NewProbe()
		for _, app := range probe.Children(dir, "Office app data", 256) {
			entry := probe.Inspect(app, "Office app directory entry", "")
			if entry.Info == nil {
				return errOfficeApp
			}
			if !entry.Info.IsDir() {
				continue
			}
			db := filepath.Join(app, "host", "agent.db")
			if probe.Inspect(db, "Office app database", "file").Status == "missing" {
				continue
			}
			appFiles++
			if appFiles > 256 {
				return errOfficeApp
			}
			if err := observeOfficeApp(sdk, db, filepath.Base(app), locations[dir]); err != nil {
				return err
			}
		}
		if len(probe.Issues) != 0 {
			return errOfficeApp
		}
	}
	end, ok := fileIdentity(sdk, "dir")
	if !ok || !slicesEqualID(sdkID, end) {
		return errOfficeApp
	}
	return nil
}

var officeJobID = regexp.MustCompile("^[1-9][0-9]*$")

// QwenWork 2.5.1 PathManager.hostIdentityRoot supports both legacy-v1 and
// identities layouts. Numbered migration jobs may use a shortened directory.
func officeAppDirectories(sdk, owner string) []string {
	dirs := []string{filepath.Join(sdk, "app-data")}
	if owner == "" {
		return dirs
	}
	digest := sha([]byte(owner))
	dirs = append(dirs,
		filepath.Join(sdk, "qwapp-identities", digest, "app-data"),
		filepath.Join(sdk, "identities", digest, "qwapp", "app-data"),
	)
	if filepath.Base(filepath.Dir(sdk)) == "v2" && officeJobID.MatchString(filepath.Base(sdk)) {
		dirs = append(dirs, filepath.Join(sdk, "identities", officeShortKey(digest), "qwapp", "app-data"))
	}
	return dirs
}

func officeShortKey(digest string) string {
	n, _ := new(big.Int).SetString(digest, 16)
	key := strings.Repeat("0", 16) + n.Text(36)
	return key[len(key)-16:]
}

var officeAppSegment = regexp.MustCompile(`^[a-z0-9._-]{1,120}$`)
var officeReservedName = regexp.MustCompile(`^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)`)

func officeAppFolder(id string) string {
	if !officeAppSegment.MatchString(id) || strings.HasPrefix(id, "id-") || strings.HasSuffix(id, ".") || officeReservedName.MatchString(id) {
		return "id-" + sha([]byte(id))
	}
	return id
}

func observeOfficeApp(root, db, folder string, chats map[string][]doc) error {
	id, ok := fileIdentity(db, "file")
	if !ok {
		return errOfficeApp
	}
	err := native.ReadOnlySQLite(root, db, func(ctx context.Context, tx *sql.Tx) error {
		if err := officeStoredColumns(ctx, tx, map[string]string{
			"app_agent_metadata": "app_id", "agent_sessions": "id kind revision",
			"agent_session_native_bindings": "session_id installation_id chat_id sub_chat_id creation_status",
		}); err != nil {
			return err
		}
		var app string
		const storedApp = "SELECT app_id FROM app_agent_metadata WHERE typeof(app_id)='text' AND (SELECT count(*) FROM app_agent_metadata)=1"
		if err := tx.QueryRowContext(ctx, storedApp).Scan(&app); err != nil || app == "" || strings.TrimSpace(app) != app || len(utf16.Encode([]rune(app))) > 256 || officeAppFolder(app) != folder {
			return errOfficeApp
		}
		const q = `SELECT b.chat_id,b.sub_chat_id,b.session_id,b.installation_id,b.creation_status,s.revision,s.kind
			FROM agent_session_native_bindings b LEFT JOIN agent_sessions s ON s.id=b.session_id
			ORDER BY b.chat_id,b.session_id`
		return query(ctx, tx, q, func(binding doc) error {
			selected := chats[text(binding["chat_id"])]
			if len(selected) == 0 {
				return nil
			}
			sub := text(binding["sub_chat_id"])
			revision, ok := binding["revision"].(int64)
			if !ok || revision < 1 || binding["kind"] != "desk" || text(binding["session_id"]) == "" || text(binding["installation_id"]) == "" {
				return errOfficeApp
			}
			switch text(binding["creation_status"]) {
			case "prepared", "accepted", "uncertain", "deleted":
			default:
				return errOfficeApp
			}
			match := doc{"database_identity": id, "sub_chat_id": sub, "creation_status": binding["creation_status"], "revision": revision,
				"binding_sha256": sha(python([]any{db, app, binding["installation_id"], binding["session_id"]}, true))}
			matched := false
			for _, row := range selected {
				children, _ := row["sub_chats"].([]doc)
				for _, child := range children {
					if child["id"] == sub {
						row["app_bindings"] = append(row["app_bindings"].([]doc), match)
						matched = true
						break
					}
				}
			}
			if !matched {
				return errOfficeApp
			}
			return nil
		})
	})
	end, ok := fileIdentity(db, "file")
	if err != nil || !ok || !slicesEqualID(id, end) {
		return errOfficeApp
	}
	return nil
}
