package skillmgr

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

//go:embed client-model.schema.json
var schemaSource string

var stableID = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Use the embedded schema's absolute $id as the in-memory resource key.
// A relative filename would treat '#' in the working directory as a fragment.
var registrySchema = jsonschema.MustCompileString("https://work-skills.local/schema/client-model-v3.json", schemaSource)

func asJSON(v any) any {
	b, _ := json.Marshal(v)
	var x any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	_ = d.Decode(&x)
	return x
}
func (c *source) validateModel() error {
	if c.cfg.Version != 3 {
		return nil
	}
	if e := registrySchema.Validate(asJSON(c.raw)); e != nil {
		return fmt.Errorf("Invalid client model: %w", e)
	}
	for _, group := range []string{"consumers", "adapters", "mountPoints"} {
		for id := range object(c.raw[group]) {
			if !stableID.MatchString(id) {
				return fmt.Errorf("invalid %s ID %s", group, id)
			}
		}
	}
	for id, m := range c.cfg.Mounts {
		r := expandPath(m.Root, c.root, c.config)
		project := expandPath(m.Project, c.root, c.config)
		if !filepath.IsAbs(r) || !filepath.IsLocal(filepath.Base(r)) {
			return fmt.Errorf("%s.root must be absolute", id)
		}
		if m.Include != nil && m.Exclude != nil || ((m.Include != nil || m.Exclude != nil) && (m.Selection == "none" || m.Manifest != "")) {
			return fmt.Errorf("%s has incompatible Skill filters", id)
		}
		if m.Project != "" && (!filepath.IsAbs(project) || !within(r, project) || norm(r) == norm(project) || m.Include == nil) {
			return fmt.Errorf("%s projectRoot requires an included descendant mount", id)
		}
		if m.Manifest != "" && norm(expandPath(m.Manifest, c.root, c.config)) != norm(strings.TrimSuffix(r, filepath.Ext(r))+".json") {
			return fmt.Errorf("unexpected discovery manifest path for %s", id)
		}
	}
	consumers := object(c.raw["consumers"])
	for id, raw := range consumers {
		d := object(object(raw)["detector"])
		paths, cmds := listStrings(d["paths"]), listStrings(d["commands"])
		if len(paths)+len(cmds) == 0 {
			return fmt.Errorf("%s.detector must declare a command or path", id)
		}
		for _, p := range paths {
			if !filepath.IsAbs(expandPath(p, c.root, c.config)) {
				return fmt.Errorf("%s detector path must be absolute", id)
			}
		}
	}
	for id, raw := range object(c.raw["adapters"]) {
		a := object(raw)
		management := object(a["management"])
		ids := listStrings(a["consumerIds"])
		mids := listStrings(a["mountPointIds"])
		detector := textValue(a["consumerDetection"])
		if !slices.Contains(ids, detector) {
			return fmt.Errorf("invalid consumerDetection for %s", id)
		}
		for _, cid := range ids {
			c := object(consumers[cid])
			if c == nil || management["manageByDefault"] == true && (c["status"] != "confirmed" || management["status"] != "confirmed") {
				return fmt.Errorf("invalid consumer or default policy for %s", id)
			}
		}
		for _, mid := range mids {
			if _, ok := c.cfg.Mounts[mid]; !ok {
				return fmt.Errorf("unknown mount %s", mid)
			}
		}
		for _, d := range a["discoveryRoots"].([]any) {
			if !slices.Contains(mids, textValue(object(d)["mountPointId"])) {
				return fmt.Errorf("unknown discoveryRoot in %s", id)
			}
		}
		evidence := object(object(a["linkSupport"])["evidence"])
		if url := textValue(evidence["sourceUrl"]); url != "" && !strings.HasPrefix(url, "https://") {
			return fmt.Errorf("invalid sourceUrl for %s", id)
		}
		if policy := c.pythonPolicy(id); policy != nil && (!filepath.IsAbs(policy.expected) || policy.command == "" || strings.TrimSpace(textValue(object(a["pythonRuntimeVerification"])["captureCommand"])) == "") {
			return fmt.Errorf("invalid Python runtime policy for %s", id)
		}
		if binding := object(a["runtimeBinding"]); binding != nil {
			fields := []string{"binaryPath", "homePath"}
			if binding["resolver"] == "t3-provider" {
				fields = []string{"settingsPath", "frontendPath"}
			}
			for _, field := range fields {
				if !filepath.IsAbs(c.bindingPath(binding, field)) {
					return fmt.Errorf("%s.%s must be absolute", id, field)
				}
			}
			v := textValue(binding["skillsSubdir"])
			if !filepath.IsLocal(v) || slices.Contains(strings.Split(strings.ReplaceAll(v, "\\", "/"), "/"), "..") {
				return fmt.Errorf("invalid skillsSubdir for %s", id)
			}
		}
	}
	return nil
}
func (c *source) detect() []document {
	rows := []document{}
	consumers := object(c.raw["consumers"])
	for _, id := range keys(consumers) {
		r := object(consumers[id])
		d := object(r["detector"])
		cmds, paths := listStrings(d["commands"]), listStrings(d["paths"])
		hits, files := []string{}, []string{}
		for _, cmd := range cmds {
			if _, e := exec.LookPath(cmd); e == nil {
				hits = append(hits, cmd)
			}
		}
		for _, p := range paths {
			path := expandPath(p, c.root, c.config)
			if _, e := os.Stat(path); e == nil {
				files = append(files, path)
			}
		}
		n := len(hits) + len(files)
		state, detail := "installed", "configured detector evidence matched"
		if n == 0 {
			state, detail = "not_installed", "no detector signal matched; report only and do not create discovery roots"
		} else if r["status"] == "ambiguous" || d["mode"] == "all" && n != len(cmds)+len(paths) {
			state, detail = "ambiguous", "partial or explicitly ambiguous evidence; native verification is required"
		}
		rows = append(rows, document{"id": id, "state": state, "commandHits": hits, "pathHits": files, "details": detail})
	}
	return rows
}
