package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var errUnverified = errors.New("store_identity_unverified")
var serverID = regexp.MustCompile(`^srv_[A-Za-z0-9_-]{1,128}$`)
var envID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@/%-]{0,255}$`)

func normalPath(s string) string {
	s = filepath.Clean(s)
	if runtime.GOOS == "windows" {
		return strings.ToLower(s)
	}
	return s
}

// Resolve each ancestor separately. Explicit store lookup must never turn an
// inaccessible directory or a replaced file into an empty, qualified store.
func inspectPath(path string, directory bool) (os.FileInfo, hostfs.IdentityInfo, error) {
	var zero hostfs.IdentityInfo
	if hostfs.Local(path) == "" {
		return nil, zero, errUnverified
	}
	v := hostfs.NewProbe().Entry(path)
	switch v.Status {
	case "missing":
		return nil, zero, os.ErrNotExist
	case "unreadable":
		// Entry masks the cause. Retain permission denial when the OS confirms it.
		if _, err := os.Lstat(path); errors.Is(err, os.ErrPermission) {
			return nil, zero, err
		}
		return nil, zero, errUnverified
	case "present":
	default:
		return nil, zero, errUnverified
	}
	if v.Info == nil || directory && !v.Info.IsDir() || !directory && !v.Info.Mode().IsRegular() {
		return nil, zero, errUnverified
	}
	id, ok := hostfs.Identity(path, v.Info)
	if !ok || !directory && id.Links != 1 {
		return nil, zero, errUnverified
	}
	return v.Info, id, nil
}

func identityFile(path string, pattern *regexp.Regexp) (string, error) {
	info, id, err := inspectPath(path, false)
	if err != nil {
		return "", err
	}
	if info.Size() > 256 {
		return "", errUnverified
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", errUnverified
	}
	body, err := io.ReadAll(io.LimitReader(f, 257))
	if err != nil || len(body) > 256 {
		return "", errUnverified
	}
	after, last, err := inspectPath(path, false)
	if err != nil || id != last || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) || info.Size() != int64(len(body)) {
		return "", errUnverified
	}
	value := strings.TrimSpace(string(body))
	if !utf8.Valid(body) || !pattern.MatchString(value) {
		return "", errUnverified
	}
	return value, nil
}

func owner(q object, hostname string) (object, error) {
	raw, client := str(q["root"]), str(q["client"])
	if hostfs.Local(raw) == "" {
		return nil, errUnverified
	}
	root := filepath.Clean(raw)
	_, rootID, err := inspectPath(root, client != "cindy")
	if err != nil {
		return nil, err
	}
	phys := []any{rootID.Device, json.Number(rootID.File)}
	var instance any
	switch client {
	case "paseo":
		instance, err = identityFile(filepath.Join(root, "server-id"), serverID)
	case "t3code":
		instance, err = identityFile(filepath.Join(root, "userdata", "environment-id"), envID)
		if err != nil {
			break
		}
		database := filepath.Join(root, "userdata", "statev2.sqlite")
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			st, id, e := inspectPath(database+suffix, false)
			if suffix != "" && errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil {
				return nil, e
			}
			if st.Size() > 512<<20 {
				return nil, errUnverified
			}
			if suffix == "" {
				phys = append(phys, id.Device, json.Number(id.File))
			}
		}
	case "orca":
		journal := "agent-session-journal.db"
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			_, e := os.Lstat(filepath.Join(root, "agent-session-domain.db"+suffix))
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil {
				return nil, e
			}
			journal = "agent-session-domain.db"
			break
		}
		_, id, e := inspectPath(filepath.Join(root, journal), false)
		if e != nil {
			return nil, e
		}
		phys = append(phys, id.Device, json.Number(id.File))
	}
	if err != nil {
		return nil, err
	}
	identity := object{"client": client, "root": root, "instance_id": instance,
		"store_id": digest([]any{hostname, client, normalPath(root), phys, instance})}
	home, homeErr := os.UserHomeDir()
	if q["destination"] != localOwner && homeErr == nil {
		for c, suffix := range map[string]string{"native": "codex-home", "claude": "claude-home"} {
			if client == c && normalPath(root) == normalPath(filepath.Join(home, ".xdt-server", "v1", suffix)) {
				identity["cindy_ssh_provider"] = strings.TrimSuffix(suffix, "-home")
			}
		}
	}
	if client == "pi" {
		agent := str(q["pi_agent_dir"])
		if agent != "" && hostfs.Local(agent) == "" {
			return nil, errors.New("remote_pi_absolute_agent_directory_required")
		}
		if agent == "" {
			agent = os.Getenv("PI_CODING_AGENT_DIR")
			if agent == "" {
				if homeErr != nil {
					return nil, errUnverified
				}
				agent = filepath.Join(home, ".pi", "agent")
			} else {
				if agent == "~" || strings.HasPrefix(agent, "~/") || strings.HasPrefix(agent, `~\`) {
					if homeErr != nil {
						return nil, errUnverified
					}
					agent = filepath.Join(home, strings.TrimLeft(agent[1:], `/\`))
				}
				if !filepath.IsAbs(agent) {
					agent, err = filepath.Abs(agent)
					if err != nil {
						return nil, err
					}
				}
			}
		}
		agent = filepath.Clean(agent)
		_, id, e := inspectPath(agent, true)
		if e != nil {
			return nil, e
		}
		identity["agent_dir"] = agent
		identity["store_id"] = digest([]any{identity["store_id"], normalPath(agent), id.Device, json.Number(id.File)})
	}
	return identity, nil
}

func inspectStore(q object) (object, int) {
	hostname, err := os.Hostname()
	result := object{"protocol": protocol, "diagnostic": diagnostic, "destination": q["destination"], "manager_version": managerVersion, "execution_host": hostname}
	var identity object
	if err == nil {
		identity, err = owner(q, hostname)
	}
	if err == nil {
		result["owner"] = identity
		result["goal_status"] = "complete"
		return result, 0
	}
	result["goal_status"] = "blocked"
	switch {
	case errors.Is(err, os.ErrNotExist):
		result["error"] = "store_path_or_identity_file_missing"
	case errors.Is(err, os.ErrPermission):
		result["error"] = "store_access_denied"
	default:
		result["error"] = fmt.Sprint(errUnverified)
	}
	return result, 1
}
