package maintenance

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"strings"
)

type base struct {
	path, engine string
	markers      []string
}

func bases(client string) []base {
	switch client {
	case "cindy":
		return []base{{"codex-package", "codex", []string{"bin/codex.exe", "bin/codex"}}, {"codex", "codex", []string{"codex.exe", "codex"}}, {"claude-code", "claude", []string{"claude.exe", "claude"}}, {"pi", "pi", []string{"pi.exe", "pi", "node_modules/@mariozechner/pi-coding-agent/package.json"}}}
	case "codex":
		out := []base{}
		for _, role := range []string{"standalone", "app-server", "app-server-daemon"} {
			out = append(out, base{"packages/" + role + "/releases", "codex", []string{"bin/codex.exe", "bin/codex", "codex.exe", "codex"}})
		}
		return append(out, base{".sandbox-bin", "codex-command-runner", nil})
	case "claude":
		return []base{{"versions", "claude", []string{"claude.exe", "claude"}}, {"share/claude/versions", "claude", []string{"claude.exe", "claude"}}, {"bin", "claude", nil}}
	case "codex-desktop":
		return []base{{"bin", "codex", []string{"codex.exe", "codex"}}}
	case "t3code":
		out := []base{}
		for _, k := range []string{"codex", "antigravity"} {
			for _, p := range []string{"win32-x64", "win32-arm64", "linux-x64", "linux-arm64", "darwin-x64", "darwin-arm64"} {
				m := []string{"codex.exe", "codex"}
				if k == "antigravity" {
					m = []string{"agy_acp_server.exe", "agy_acp_server.par"}
				}
				out = append(out, base{"tools/" + k + "/" + p + "/versions", k, m})
			}
		}
		return out
	default:
		return nil
	}
}
func permissions(i os.FileInfo) int {
	m := i.Mode()
	v := int(m.Perm())
	if isWindows {
		return v &^ 0111
	}
	if m&os.ModeSetuid != 0 {
		v |= 04000
	}
	if m&os.ModeSetgid != 0 {
		v |= 02000
	}
	if m&os.ModeSticky != 0 {
		v |= 01000
	}
	return v
}

func snapshot(root, rel string) (object, error) {
	files, ds := []object{}, []object{}
	pending := []string{rel}
	for len(pending) > 0 {
		last := len(pending) - 1
		s := pending[last]
		pending = pending[:last]
		p, e := checked(root, s)
		if e != nil {
			return nil, e
		}
		i, id, e := plain(p)
		if e != nil {
			return nil, e
		}
		if i.IsDir() {
			entries, e := names(root, s)
			if e != nil {
				return nil, e
			}
			ds = append(ds, object{"path": s, "identity": jsonID(id), "entries": entries})
			for j := len(entries) - 1; j >= 0; j-- {
				pending = append(pending, s+"/"+entries[j])
			}
		} else {
			files = append(files, object{"path": s, "identity": jsonID(id), "size": i.Size(), "mode": permissions(i), "mtime_ns": i.ModTime().UnixNano()})
		}
		if len(files)+len(ds)+len(pending) > entryBudget || strings.Count(s, "/") > 128 {
			return nil, errFrozen
		}
	}
	return object{"files": files, "directories": ds}, nil
}
func canonical(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if e := enc.Encode(v); e != nil {
		return nil, e
	}
	// Match ensure_ascii=False for JSON strings while preserving literal backslashes.
	raw := bytes.TrimSuffix(b.Bytes(), []byte{'\n'})
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			if raw[i+1] == '\\' {
				out = append(out, '\\', '\\')
				i++
				continue
			}
			if bytes.HasPrefix(raw[i:], []byte("\\u2028")) {
				out = append(out, "\u2028"...)
				i += 5
				continue
			}
			if bytes.HasPrefix(raw[i:], []byte("\\u2029")) {
				out = append(out, "\u2029"...)
				i += 5
				continue
			}
		}
		out = append(out, raw[i])
	}
	return out, nil
}
func token(v any) (string, error) {
	b, e := canonical(v)
	if e != nil {
		return "", e
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
func version(s string) bool { return len(s) <= 64 && release.MatchString(s) }

var release = regexp.MustCompile(`^v?[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}(-[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*)?(\+[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*)?$`)
var triple = regexp.MustCompile(`^(.+)-(x86_64|aarch64)-(pc-windows-msvc|unknown-linux-(gnu|musl)|apple-darwin)$`)
var helperRE = regexp.MustCompile(`^codex-command-runner-(.+)\.exe$`)
var claudeOld = regexp.MustCompile(`^claude\.exe\.old\.\d{13}\.\d+$`)
var piOld = regexp.MustCompile(`^\d+\.\d+\.\d+-[0-9a-f-]{36}$`)

func (r *review) runtimeUnits() (object, error) {
	root, client := r.p.root, r.p.client
	candidates, bad, containers := []object{}, []object{}, []object{}
	gap := func(rel, reason string) {
		row := object{"path": rel, "reason": reason, "file_count": nil, "logical_bytes": nil, "allocated_bytes": nil}
		n, b, e := metadata(root, rel)
		if e != nil {
			row["measurement_reason"] = "unreadable_linked_or_budgeted"
		} else {
			row["file_count"] = n
			row["logical_bytes"] = b
		}
		bad = append(bad, row)
	}
	container := func(path string) (object, error) {
		ss, e := names(root, path)
		if e != nil {
			return nil, e
		}
		p, e := checked(root, path)
		if e != nil {
			return nil, e
		}
		_, id, e := plain(p)
		var value any
		if e == nil {
			value = jsonID(id)
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
		return object{"path": path, "entries": ss, "identity": value}, nil
	}
	for _, b := range bases(client) {
		c, e := container(b.path)
		if e != nil {
			gap(b.path, "runtime_container_unreadable_or_linked")
			continue
		}
		containers = append(containers, c)
		for _, s := range c["entries"].([]string) {
			t, h := triple.FindStringSubmatch(s), helperRE.FindStringSubmatch(s)
			target := client == "codex" && len(t) > 0 && version(t[1])
			helper := client == "codex" && b.path == ".sandbox-bin" && len(h) > 0 && version(h[1])
			copy := client == "codex" && b.path == ".sandbox-bin" && contains([]string{"codex.exe", "codex-command-runner.exe"}, s)
			launcher := client == "claude" && b.path == "bin" && (s == "claude.exe" || claudeOld.MatchString(s))
			rel := b.path + "/" + s
			if client == "claude" && b.path == "bin" && !launcher {
				continue
			}
			if !version(s) && !hexOwner.MatchString(s) && !target && !helper && !copy && !launcher && !(b.engine == "pi" && piOld.MatchString(s)) {
				if client == "codex" {
					gap(rel, "runtime_unit_name_unrecognized")
				}
				continue
			}
			p, e := checked(root, rel)
			if e != nil {
				gap(rel, "runtime_unit_unreadable_linked_or_unknown")
				continue
			}
			i, _, e := plain(p)
			markers := []string{}
			if e == nil {
				if (client == "claude" || helper || copy) && i.Mode().IsRegular() {
					markers = append(markers, rel)
				} else {
					for _, m := range b.markers {
						name := rel + "/" + m
						p, err := checked(root, name)
						if err != nil {
							e = err
							break
						}
						st, _, err := plain(p)
						if errors.Is(err, os.ErrNotExist) {
							continue
						}
						if err != nil || !st.Mode().IsRegular() {
							e = errFrozen
							break
						}
						markers = append(markers, name)
					}
				}
			}
			if e != nil || len(markers) == 0 {
				gap(rel, "runtime_unit_unreadable_linked_or_unknown")
				continue
			}
			shot, e := snapshot(root, rel)
			if e != nil {
				gap(rel, "runtime_unit_unreadable_linked_or_unknown")
				continue
			}
			var total int64
			fs := shot["files"].([]object)
			for _, f := range fs {
				n := f["size"].(int64)
				total += n
				if n > byteBudget || total > 4<<30 {
					e = errFrozen
					break
				}
			}
			again, second := snapshot(root, rel)
			if e != nil || second != nil || !reflect.DeepEqual(again, shot) {
				gap(rel, "runtime_unit_unreadable_linked_or_unknown")
				continue
			}
			sha, e := token(shot)
			if e != nil {
				return nil, e
			}
			engine := b.engine
			if copy && s == "codex.exe" {
				engine = "codex"
			}
			candidates = append(candidates, object{"path": rel, "engine": engine, "markers": markers, "snapshot_sha256": sha, "file_count": len(fs), "logical_bytes": total})
		}
	}
	for _, c := range containers {
		again, e := container(c["path"].(string))
		if e != nil || !reflect.DeepEqual(again, c) {
			return nil, errValue
		}
	}
	for _, items := range [][]object{candidates, bad} {
		for _, item := range items {
			v := object{}
			for k, x := range item {
				v[k] = x
			}
			v["category"] = "runtimes"
			if _, ok := item["markers"]; ok {
				v["decision"] = "retain"
				v["reason"] = "runtime_review_required_or_preserved"
			} else {
				v["decision"] = "unqualified"
			}
			r.rows = append(r.rows, v)
		}
	}
	return object{"candidates": candidates, "unqualified": bad, "containers": containers, "coverage": "recognized_install_units", "selection_and_consumers": "requires_reviewer_assessment"}, nil
}
