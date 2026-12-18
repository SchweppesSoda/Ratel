package skillmgr

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Python's default JSON separators are part of the persisted launch identity.
func spacedJSON(raw []byte) []byte {
	var out bytes.Buffer
	quoted, escaped := false, false
	for _, b := range raw {
		out.WriteByte(b)
		if quoted {
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				quoted = false
			}
		} else if b == '"' {
			quoted = true
		} else if b == ',' || b == ':' {
			out.WriteByte(' ')
		}
	}
	return out.Bytes()
}

func bindingDigest(v any) (string, error) {
	b, err := asciiJSON(v)
	if err != nil {
		return "", err
	}
	return hashBytes(spacedJSON(b)), nil
}

func bindingFile(path string, version bool) (document, error) {
	resolved, err := resolve(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return nil, errors.New("Runtime identity requires a regular file")
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return nil, err
	}
	v := document{"path": path, "resolvedPath": resolved, "size": before.Size(), "mtimeNs": before.ModTime().UnixNano(), "sha256": fmt.Sprintf("%x", h.Sum(nil))}
	if version {
		v["version"], err = frontendVersion(f, path, before.Size())
		if err != nil {
			return nil, err
		}
	}
	after, err := os.Stat(path)
	physical, pe := resolve(path)
	if err != nil || pe != nil || norm(physical) != norm(resolved) || !stable(before, after) {
		return nil, errors.New("Runtime changed while its identity was being read")
	}
	return v, nil
}

func frontendVersion(f *os.File, path string, length int64) (string, error) {
	const maxHeader = 16 << 20
	const maxPackage = 1 << 20
	data := io.NewSectionReader(f, 0, length)
	var src io.Reader = data
	if strings.EqualFold(filepath.Ext(path), ".asar") {
		var hdr [4]uint32
		if err := binary.Read(data, binary.LittleEndian, &hdr); err != nil {
			return "", err
		}
		if hdr[3] > maxHeader || int64(hdr[3])+16 > length {
			return "", errors.New("Frontend archive header exceeds the inspection limit")
		}
		raw := make([]byte, hdr[3])
		if _, err := io.ReadFull(data, raw); err != nil {
			return "", err
		}
		tree, err := hostfs.DecodeJSON(raw)
		if err != nil {
			return "", err
		}
		entry := object(object(object(tree)["files"])["package.json"])
		size, err := strconv.ParseInt(fmt.Sprint(entry["size"]), 10, 64)
		offset, oe := strconv.ParseInt(textValue(entry["offset"]), 10, 64)
		base := int64(8) + int64(hdr[1])
		if err != nil || oe != nil || entry["unpacked"] == true || size < 0 || size > maxPackage || offset < 0 || base > length || offset > length-base || size > length-base-offset {
			return "", errors.New("Frontend package metadata cannot be inspected")
		}
		src = io.NewSectionReader(f, base+offset, size)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	dec := json.NewDecoder(src)
	if err := dec.Decode(&pkg); err != nil || dec.Decode(new(any)) != io.EOF || strings.TrimSpace(pkg.Version) == "" {
		return "", errors.New("Frontend version is unavailable")
	}
	return pkg.Version, nil
}

func (s *source) bindingPath(d document, key string) string {
	raw := textValue(d[key])
	if raw == "" {
		return ""
	}
	return filepath.Clean(expandPath(raw, s.root, s.config))
}

func allowedEnvironmentPath(env document, key, def string) (string, error) {
	if v, ok := env[key]; ok {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return "", fmt.Errorf("Runtime home field %s requires an explicit literal path", key)
		}
		return s, nil
	}
	return def, nil
}

func t3Launch(settingsPath string, policy document) (binaryPath, home string, provider document, err error) {
	// Errors from the parser must never echo the provider configuration or secrets.
	const unknown = "Runtime identity could not be inspected (ValueError)"
	f, err := os.Open(settingsPath)
	if err != nil {
		return "", "", nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return "", "", nil, err
	}
	parsed, err := hostfs.DecodeJSON(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	if err != nil {
		return "", "", nil, errors.New(unknown)
	}
	instance := object(object(object(parsed)["providerInstances"])[textValue(policy["instanceId"])])
	if instance == nil || instance["driver"] != policy["driver"] {
		return "", "", nil, errors.New(unknown)
	}
	getMap := func(key string) document {
		if _, ok := instance[key]; !ok {
			return document{}
		}
		return object(instance[key])
	}
	cfg, env := getMap("config"), getMap("environment")
	if cfg == nil || env == nil {
		return "", "", nil, errors.New(unknown)
	}
	for _, d := range []document{instance, cfg} {
		if v, exists := d["enabled"]; exists {
			flag, ok := v.(bool)
			if !ok && v != nil {
				return "", "", nil, errors.New(unknown)
			}
			if !flag {
				return "", "", nil, errors.New("Selected T3 provider instance is disabled")
			}
		}
	}
	binaryPath = textValue(cfg["binaryPath"])
	if !filepath.IsAbs(binaryPath) {
		return "", "", nil, errors.New("T3 runtime binding requires an absolute configured binaryPath")
	}
	envHome := "HOME"
	if runtime.GOOS == "windows" {
		envHome = "USERPROFILE"
	}
	fallback, _ := os.UserHomeDir()
	userHome, err := allowedEnvironmentPath(env, envHome, fallback)
	if err != nil {
		return "", "", nil, err
	}
	home = filepath.Join(userHome, ".gemini")
	if policy["driver"] == "claudeAgent" {
		if v := cfg["homePath"]; v != nil {
			h, ok := v.(string)
			if !ok {
				return "", "", nil, errors.New(unknown)
			}
			home = h
		} else {
			home = ""
		}
		if home == "" {
			home, err = allowedEnvironmentPath(env, "CLAUDE_CONFIG_DIR", filepath.Join(userHome, ".claude"))
			if err != nil {
				return "", "", nil, err
			}
		}
	}
	if strings.HasPrefix(home, "~/") || strings.HasPrefix(home, "~\\") {
		home = filepath.Join(userHome, home[2:])
	}
	allow := document{}
	for _, k := range []string{"CLAUDE_CODE_SAFE_MODE", "CLAUDE_CODE_SIMPLE"} {
		if v, ok := env[k]; ok {
			allow[k] = v
		}
	}
	args, err := bindingDigest(cfg["launchArgs"])
	if err != nil {
		return "", "", nil, err
	}
	mode, err := bindingDigest(allow)
	if err != nil {
		return "", "", nil, err
	}
	provider = document{"settingsPath": settingsPath, "instanceId": policy["instanceId"], "driver": policy["driver"], "launchArgsSha256": args, "skillModeEnvironmentSha256": mode}
	return filepath.Clean(binaryPath), filepath.Clean(home), provider, nil
}

func (s *source) bindingFor(aid, mid string) (document, error) {
	a := object(object(s.raw["adapters"])[aid])
	policy := object(a["runtimeBinding"])
	m, ok := s.cfg.Mounts[mid]
	if !ok || policy == nil {
		return nil, errors.New("Selected adapter has no runtimeBinding policy")
	}
	if m.Project != "" {
		found := false
		for _, item := range a["discoveryRoots"].([]any) {
			other := s.cfg.Mounts[textValue(object(item)["mountPointId"])]
			if other.Project == "" {
				m = other
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("A runtime-bound project requires a registered runtime-home mount")
		}
	}
	root := filepath.Clean(expandPath(m.Root, s.root, s.config))
	bin, home := s.bindingPath(policy, "binaryPath"), s.bindingPath(policy, "homePath")
	subdir := strings.ReplaceAll(textValue(policy["skillsSubdir"]), "\\", "/")
	snap := document{"resolver": policy["resolver"], "mountRoot": root, "skillsSubdir": subdir}
	if policy["resolver"] == "t3-provider" {
		settings, frontend := s.bindingPath(policy, "settingsPath"), s.bindingPath(policy, "frontendPath")
		if !filepath.IsAbs(settings) || !filepath.IsAbs(frontend) {
			return nil, errors.New("T3 settings and frontend paths must be absolute")
		}
		var err error
		bin, home, snap["provider"], err = t3Launch(settings, policy)
		if err != nil {
			return nil, err
		}
		snap["frontend"], err = bindingFile(frontend, true)
		if err != nil {
			return nil, err
		}
	}
	if !filepath.IsAbs(bin) || !filepath.IsAbs(home) {
		return nil, errors.New("Runtime binding requires absolute binary and home paths")
	}
	if norm(filepath.Join(home, filepath.FromSlash(subdir))) != norm(root) {
		return nil, errors.New("Effective runtime home does not match the configured skills root")
	}
	v, err := bindingFile(bin, false)
	if err != nil {
		return nil, err
	}
	snap["binary"], snap["home"] = v, home
	if m.Manifest != "" {
		path := filepath.Clean(expandPath(m.Manifest, s.root, s.config))
		val, err := bindingFile(path, false)
		if errors.Is(err, os.ErrNotExist) {
			val = document{"path": path, "status": "missing"}
		} else if err != nil {
			return nil, err
		}
		snap["discoveryManifest"] = val
	}
	return snap, nil
}

func (s *source) checkFrozenBindings(rows []document) error {
	for _, row := range rows {
		id, mid := textValue(row["adapterId"]), textValue(row["mountPointId"])
		snapshot, e := s.bindingFor(id, mid)
		if e != nil || !same(snapshot, row["binding"]) {
			return fmt.Errorf("Runtime binding changed for %s; review the original journal", id)
		}
		pc := document{}
		for _, path := range bindingInputs(snapshot) {
			observed, err := fingerprint(path)
			if err != nil {
				return err
			}
			pc[norm(path)] = observed
		}
		if !same(pc, row["preconditions"]) {
			return fmt.Errorf("Runtime binding input changed for %s; review the original journal", id)
		}
	}
	return nil
}

func bindingInputs(snapshot document) []string {
	paths := []string{textValue(object(snapshot["binary"])["path"])}
	if p := object(snapshot["provider"]); p != nil {
		paths = append(paths, textValue(p["settingsPath"]), textValue(object(snapshot["frontend"])["path"]))
	}
	if m := object(snapshot["discoveryManifest"]); m != nil {
		paths = append(paths, textValue(m["path"]))
	}
	return paths
}
