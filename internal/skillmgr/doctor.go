package skillmgr

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func equalIDs(ids []string, v any) bool {
	a := slices.Clone(ids)
	b := listStrings(v)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func validEvidence(v any) bool {
	d := object(v)
	date, e := time.Parse("2006-01-02", textValue(d["verifiedOn"]))
	return e == nil &&
		date.Format("2006-01-02") <= time.Now().Format("2006-01-02") &&
		d["method"] == "manual-native-check" && d["instructionsAcknowledged"] == true &&
		strings.TrimSpace(textValue(d["verifiedVersion"])) != ""
}

// Evidence is per reader and per body. A path or a byte match never grants
// deployment ownership, even when a client has confirmed a successful load.
func (s *source) verificationPath(id, mid, name string) string {
	key := strings.Join([]string{norm(s.root), id, mid, name}, "\x00")
	return filepath.Join(s.state, "verifications", hashBytes([]byte(key))+".json")
}

func (s *source) observation(root, name string) (document, error) {
	var gaps []document
	matches := named(root, name, &gaps)
	if len(gaps) != 0 || len(matches) != 1 || matches[0].state != "skill" {
		return nil, fmt.Errorf("Expected one unambiguous %s under %s, found %d entries and %d scan gaps", name, root, len(matches), len(gaps))
	}
	match := matches[0]
	src := filepath.Join(s.skills, name)
	sourceInfo, err := os.Lstat(src)
	if err != nil || !sourceInfo.IsDir() || sourceInfo.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return nil, fmt.Errorf("Cannot verify the source directory for %s", name)
	}
	meta, _, err := metadata(filepath.Join(src, "SKILL.md"))
	if err != nil || meta["name"] != name {
		return nil, fmt.Errorf("Unconfirmed source Skill name %s", name)
	}
	hash, err := treeDigest(src)
	if err != nil {
		return nil, err
	}
	relation := "same_original"
	if norm(match.physical) != norm(src) {
		copyHash, err := treeDigest(match.physical)
		if err != nil || copyHash != hash {
			return nil, fmt.Errorf("Skill content differs from %s", src)
		}
		relation = "identical_copy"
	}
	observed := document{"path": match.path, "relation": relation, "treeSha256": hash}
	for key, path := range map[string]string{"root": root, "entry": match.path, "physical": match.physical, "source": src} {
		id, err := identity(path)
		if err != nil || id["kind"] == "missing" {
			return nil, fmt.Errorf("Cannot confirm %s identity at %s", key, path)
		}
		observed[key] = id
	}
	if norm(textValue(object(observed["entry"])["physical"])) != norm(match.physical) {
		return nil, fmt.Errorf("Skill changed during verification: %s", name)
	}
	return observed, nil
}

func (s *source) validVerification(record document, id, mid, root, name string, a, observed document) bool {
	ev := object(record["evidence"])
	if record["status"] != "verified" || record["adapterId"] != id ||
		record["mountPointId"] != mid || record["skill"] != name ||
		norm(textValue(record["root"])) != norm(root) ||
		!equalIDs(listStrings(a["consumerIds"]), record["consumerIds"]) ||
		!validEvidence(ev) || !same(record["observation"], observed) {
		return false
	}
	if policy := s.pythonPolicy(id); policy != nil && policy.validate(object(ev["pythonRuntime"]), false) != nil {
		return false
	}
	if object(a["runtimeBinding"]) != nil {
		current, err := s.bindingFor(id, mid)
		return err == nil && same(current, ev["runtimeBinding"])
	}
	return true
}

func (s *source) checkClient(id string, a document, o options, save bool) (any, int) {
	name := o.last("skill")
	if !skillID.MatchString(name) || !filepath.IsLocal(name) {
		return errDoc(2, fmt.Errorf("Specify the loaded source name with --skill"))
	}
	for _, det := range s.detect() {
		if det["id"] == a["consumerDetection"] && det["state"] != "installed" {
			return errDoc(3, fmt.Errorf("Cannot verify %s: consumer detection is %v", id, det["state"]))
		}
	}
	want := o.last("mount_point")
	for _, raw := range sortedRoots(a) {
		mid := textValue(object(raw)["mountPointId"])
		m := s.cfg.Mounts[mid]
		if (want == "" && m.Project != "") || (want != "" && want != mid) {
			continue
		}
		if m.Selection == "none" || object(object(s.raw["mountPoints"])[mid])["delivery"] == "private-only" {
			continue
		}
		root := filepath.Clean(expandPath(m.Root, s.root, s.config))
		if save {
			return s.verifyClient(id, mid, root, a, o)
		}
		observed, err := s.observation(root, name)
		if err != nil {
			return errDoc(3, err)
		}
		path := s.verificationPath(id, mid, name)
		if err = ordinary(path); err != nil {
			return errDoc(3, err)
		}
		record, err := readJSON(path)
		if err != nil && !os.IsNotExist(err) {
			return errDoc(3, err)
		}
		cli, err := exec.LookPath("skillshare")
		if err != nil {
			cli = ""
		}
		report := document{
			"adapter": id, "mountPoint": mid, "root": root, "skill": name,
			"observation": observed, "skillsharePath": nullable(cli), "status": "unverified",
		}
		if !s.validVerification(record, id, mid, root, name, a, observed) {
			if record == nil {
				report["reason"] = "verification_missing"
			} else {
				report["reason"] = "verification_mismatch"
			}
			return report, 3
		}
		report["status"] = "verified"
		report["evidence"] = record["evidence"]
		return report, 0
	}
	return errDoc(2, fmt.Errorf("No eligible discovery root for %s and mount %q", id, want))
}
