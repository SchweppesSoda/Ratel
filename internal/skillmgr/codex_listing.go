package skillmgr

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

func runtimeListing(binary, home, project, name string) (document, error) {
	badSelection := errors.New("Select an absolute Codex executable and an existing absolute Codex home")
	binary, home = hostfs.Local(binary), hostfs.Local(home)
	if binary == "" || home == "" {
		return nil, badSelection
	}
	file, err := os.Stat(binary)
	if err != nil || !file.Mode().IsRegular() {
		return nil, badSelection
	}
	folder, err := os.Stat(home)
	if err != nil || !folder.IsDir() {
		return nil, badSelection
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(binary), ".exe") {
		return nil, errors.New("Select the native Codex .exe")
	}
	version, reply, err := native.ListSkills(home, binary, project)
	if err != nil {
		return nil, err
	}
	rows, ok := object(reply)["data"].([]any)
	if !ok {
		return nil, errors.New("Codex returned an unrecognized skills/list result")
	}
	var match document
	badProject := errors.New("Codex did not return one complete skills/list row for the selected project")
	for _, row := range rows {
		cwd := hostfs.Local(textValue(object(row)["cwd"]))
		if cwd == "" {
			continue
		}
		physical, e := resolve(cwd)
		if e != nil || norm(physical) != norm(project) {
			continue
		}
		if match != nil {
			return nil, badProject
		}
		match = object(row)
	}
	skills, ok := match["skills"].([]any)
	issues, haveIssues := match["errors"].([]any)
	if !ok || !haveIssues {
		return nil, badProject
	}
	entries := []document{}
	for _, raw := range skills {
		item := object(raw)
		itemName, ok := item["name"].(string)
		if !ok {
			return nil, errors.New("Codex returned an unrecognized Skill entry")
		}
		if itemName != name {
			continue
		}
		path := textValue(item["path"])
		if hostfs.Local(path) == "" {
			return nil, errors.New("Codex returned a Skill without an absolute path")
		}
		entries = append(entries, document{"name": name, "path": path, "scope": item["scope"], "enabled": item["enabled"]})
	}
	status := "queried"
	if len(issues) > 0 {
		status = "partial"
	}
	return document{"status": status, "method": "skills/list", "binary": binary, "version": version, "home": home,
		"project": project, "entries": entries, "errors": issues}, nil
}

func mergeListing(list document, entries []document, byPath map[string]document, gaps *[]document) []document {
	for _, found := range list["entries"].([]document) {
		directory := filepath.Dir(textValue(found["path"]))
		key := norm(directory)
		row := byPath[key]
		if row == nil {
			state := "unresolved"
			physical, err := resolve(directory)
			var digest string
			if err == nil {
				digest, err = treeDigest(physical)
			}
			if err != nil {
				*gaps = append(*gaps, document{"path": directory, "reason": err.Error()})
			} else {
				state = "skill"
			}
			row = document{"path": directory, "physicalPath": nullable(physical), "state": state,
				"treeSha256": nullable(digest), "origins": []document{}, "ownership": "unregistered", "maintenanceSource": nil}
			entries = append(entries, row)
			byPath[key] = row
		}
		row["origins"] = append(row["origins"].([]document), document{
			"kind": "runtime_list", "root": filepath.Dir(directory), "scope": found["scope"],
			"project": list["project"], "appliesToProject": true, "consumers": []string{"codex"},
			"mount": nil, "selectedForDeployment": nil, "manifest": nil,
		})
	}
	return entries
}

// RenderExplanation renders the CLI's default text view. JSON callers receive
// the complete report, including the named runtime and discovery origins.
func RenderExplanation(out, errOut io.Writer, report map[string]any) {
	fmt.Fprintf(out, "Skill: %s | Project: %s\n", report["name"], report["project"])
	for _, entry := range report["entries"].([]document) {
		physical := first(textValue(entry["physicalPath"]), textValue(entry["state"]))
		fmt.Fprintf(out, "%s | %s | physical: %s\n", entry["ownership"], entry["path"], physical)
	}
	for _, pair := range report["relationships"].([]document) {
		fmt.Fprintf(out, "%s | %s | %s\n", pair["kind"], pair["left"], pair["right"])
	}
	fmt.Fprintln(out, "Runtime listing:", object(report["runtime"])["status"])
	for _, gap := range report["gaps"].([]document) {
		fmt.Fprintf(errOut, "Incomplete discovery at %s: %s\n", gap["path"], gap["reason"])
	}
}
