package skillmgr

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func (s *source) evidenceDestination(raw string, runtimeEvidence bool) (string, error) {
	p := raw
	if runtimeEvidence {
		p = expandPath(p, s.root, s.config)
	}
	if !filepath.IsAbs(p) {
		if runtimeEvidence {
			return "", fmt.Errorf("Runtime evidence destination must be a new absolute path outside the repository: %s", raw)
		}
		return "", errors.New("Binding evidence requires an absolute path outside the repository")
	}
	p = filepath.Clean(p)
	if within(p, s.root) {
		if runtimeEvidence {
			return "", fmt.Errorf("Runtime evidence must be kept outside the repository: %s", p)
		}
		return "", errors.New("Binding evidence requires an absolute path outside the repository")
	}
	if _, err := os.Lstat(p); err == nil {
		return "", fmt.Errorf("Refusing to overwrite existing runtime evidence path: %s", p)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if runtimeEvidence {
		if err := plainAncestors(filepath.Dir(p)); err != nil {
			return "", err
		}
	} else {
		parent, err := resolve(filepath.Dir(p))
		if err != nil {
			return "", err
		}
		if within(parent, s.root) {
			return "", errors.New("Binding evidence requires an absolute path outside the repository")
		}
		p = filepath.Join(parent, filepath.Base(p))
	}
	return p, nil
}

// Publish through the original parent. The new file cannot replace another
// process's evidence, even if both captures pass the preliminary checks.
func publishEvidence(path string, v document, allowParents bool) error {
	dir := filepath.Dir(path)
	if allowParents {
		base := dir
		for {
			st, e := os.Lstat(base)
			if e == nil {
				if !st.IsDir() {
					return fmt.Errorf("evidence parent is not a directory: %s", base)
				}
				break
			}
			if !errors.Is(e, os.ErrNotExist) {
				return e
			}
			next := filepath.Dir(base)
			if next == base {
				return e
			}
			base = next
		}
		if e := plainAncestors(base); e != nil {
			return e
		}
		release, e := hostfs.FenceDirectory(base)
		if e != nil {
			return e
		}
		defer release()
		if base != dir {
			rel, e := filepath.Rel(base, dir)
			if e != nil || !filepath.IsLocal(rel) {
				return errors.New("evidence directory changed")
			}
			parent, e := os.OpenRoot(base)
			if e != nil {
				return e
			}
			defer parent.Close()
			if e = parent.MkdirAll(rel, 0700); e != nil {
				return e
			}
		}
	}
	if e := plainAncestors(dir); e != nil {
		return e
	}
	st, e := os.Lstat(dir)
	if e != nil {
		return e
	}
	id, ok := hostfs.Identity(dir, st)
	if !ok {
		return errors.New("evidence parent identity unavailable")
	}
	data, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	_, e = hostfs.PublishNew(path, id, append(data, '\n'))
	return e
}

func clientCommand(s *source, verb string, o options) (any, int) {
	rawID := o.last("target")
	if len(o["target"]) != 1 {
		return errDoc(2, errors.New("Select one client adapter with --target"))
	}
	a := object(object(s.raw["adapters"])[rawID])
	if a == nil {
		return errDoc(2, fmt.Errorf("Unknown client adapter %s", rawID))
	}
	switch verb {
	case "capture":
		path := o.last("runtime_evidence")
		if path == "" {
			return errDoc(2, errors.New("clients capture requires --runtime-evidence <new-absolute-path-outside-repository>"))
		}
		policy := s.pythonPolicy(rawID)
		if policy == nil {
			return errDoc(2, fmt.Errorf("Adapter %s does not declare pythonRuntimeVerification", rawID))
		}
		exe, override, e := resolveProbe()
		if e != nil {
			return errDoc(3, e)
		}
		dest, e := s.evidenceDestination(path, true)
		if e != nil {
			return errDoc(3, e)
		}
		evidence, e := policy.capture(exe, override)
		if e != nil {
			return errDoc(3, fmt.Errorf("Python runtime evidence capture failed for %s: Invalid Python runtime evidence:\n- %w", rawID, e))
		}
		if e = publishEvidence(dest, evidence, true); e != nil {
			return errDoc(3, e)
		}
		return document{"adapter": rawID, "runtimeEvidence": dest, "systemPython": exe}, 0
	case "capture-binding":
		path := o.last("binding_evidence")
		if path == "" {
			return errDoc(2, errors.New("capture-binding requires one --target and a new --binding-evidence path"))
		}
		if object(a["runtimeBinding"]) == nil {
			return errDoc(2, errors.New("Selected adapter has no runtimeBinding policy"))
		}
		roots := a["discoveryRoots"].([]any)
		if len(roots) == 0 {
			return errDoc(2, errors.New("Adapter has no discovery root"))
		}
		snapshot, e := s.bindingFor(rawID, textValue(object(roots[0])["mountPointId"]))
		if e != nil {
			return errDoc(3, e)
		}
		if !filepath.IsAbs(path) {
			return errDoc(2, errors.New("Binding evidence requires an absolute path outside the repository"))
		}
		if parent, e := resolve(filepath.Dir(path)); within(path, s.root) || e == nil && within(parent, s.root) {
			return errDoc(2, errors.New("Binding evidence requires an absolute path outside the repository"))
		}
		dest, e := s.evidenceDestination(path, false)
		if e != nil {
			return errDoc(3, e)
		}
		evidence := document{"adapterId": rawID, "binding": snapshot, "capturedAt": time.Now().UTC().Format("2006-01-02T15:04:05.000000-07:00")}
		if e = publishEvidence(dest, evidence, false); e != nil {
			return errDoc(3, e)
		}
		return document{"adapter": rawID, "bindingEvidence": filepath.Clean(path), "binding": snapshot}, 0
	default:
		return s.checkClient(rawID, a, o, verb == "verify")
	}
}

func (s *source) verifyClient(id, mid, root string, a document, o options) (any, int) {
	version := strings.TrimSpace(o.last("verified_version"))
	if !o.enabled("confirm_native_check") {
		return errDoc(3, errors.New("Confirm a real native body load with --confirm-native-check"))
	}
	if version == "" {
		return errDoc(2, errors.New("Provide the observed client version with --verified-version"))
	}
	var binding, python document
	if object(a["runtimeBinding"]) != nil {
		if o.last("binding_evidence") == "" {
			return errDoc(3, errors.New("clients verify requires --binding-evidence captured before the native probe"))
		}
		d, e := readJSON(o.last("binding_evidence"))
		if e != nil {
			return errDoc(3, errors.New("Cannot read runtime binding evidence"))
		}
		binding = d
	} else if o.last("binding_evidence") != "" {
		return errDoc(2, errors.New("This adapter does not declare runtimeBinding"))
	}
	if policy := s.pythonPolicy(id); policy != nil {
		if o.last("runtime_evidence") == "" {
			return errDoc(3, fmt.Errorf("clients verify for %s requires --runtime-evidence captured inside that client context; run: %s", id, textValue(object(a["pythonRuntimeVerification"])["captureCommand"])))
		}
		d, e := readJSON(o.last("runtime_evidence"))
		if e != nil {
			return errDoc(3, fmt.Errorf("Cannot load Python runtime evidence for %s: %w", id, e))
		}
		if e = policy.validate(d, true); e != nil {
			return errDoc(3, fmt.Errorf("Invalid Python runtime evidence for %s:\n- %w", id, e))
		}
		python = d
	} else if o.last("runtime_evidence") != "" {
		return errDoc(2, fmt.Errorf("Adapter %s does not declare pythonRuntimeVerification; --runtime-evidence is not accepted", id))
	}
	evidence := document{"method": "manual-native-check", "verifiedVersion": version, "verifiedOn": time.Now().Format("2006-01-02"), "instructionsAcknowledged": true}
	if python != nil {
		evidence["pythonRuntime"] = python
	}
	if binding != nil {
		snapshot, e := s.bindingFor(id, mid)
		if e != nil {
			return errDoc(3, e)
		}
		if binding["adapterId"] != id || !same(binding["binding"], snapshot) {
			return errDoc(3, errors.New("Binding evidence belongs to another context or the runtime has changed"))
		}
		if e = evidenceTime(textValue(binding["capturedAt"]), true); e != nil {
			return errDoc(3, errors.New("Binding evidence has no valid recent capture time"))
		}
		evidence["runtimeBinding"] = snapshot
	}
	name := o.last("skill")
	path := s.verificationPath(id, mid, name)
	release, err := locks([]string{path, root, filepath.Join(s.state, "apply.lock")})
	if err != nil {
		return errDoc(3, err)
	}
	defer release()
	if _, err = os.Lstat(filepath.Join(s.state, "apply.lock")); !errors.Is(err, os.ErrNotExist) {
		return errDoc(3, errors.New("Review the existing source transaction before verifying a client"))
	}
	observed, err := s.observation(root, name)
	if err != nil {
		return errDoc(3, err)
	}
	record := document{
		"status": "verified", "adapterId": id, "consumerIds": listStrings(a["consumerIds"]),
		"mountPointId": mid, "root": root, "skill": name,
		"observation": observed, "evidence": evidence,
	}
	if !s.validVerification(record, id, mid, root, name, a, observed) {
		return errDoc(3, errors.New("Runtime identity changed during verification"))
	}
	configNow, err := os.ReadFile(s.config)
	if err != nil || hashBytes(configNow) != s.configDigest {
		return errDoc(3, errors.New("Client configuration changed during verification"))
	}
	if err = atomic(path, record); err != nil {
		return errDoc(3, err)
	}
	return document{"verified": []document{{"adapter": id, "mountPoint": mid, "root": root, "skill": name, "verifiedVersion": version, "observation": observed}}}, 0
}

func sortedRoots(a document) []any {
	ds := slices.Clone(a["discoveryRoots"].([]any))
	slices.SortStableFunc(ds, func(l, r any) int {
		lv, _ := object(l)["priority"].(int)
		rv, _ := object(r)["priority"].(int)
		return rv - lv
	})
	return ds
}
