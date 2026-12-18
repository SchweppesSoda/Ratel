package chromium

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const paseoRelative = "IndexedDB/paseo_app_0.indexeddb.leveldb"

func writeJSON(path string, value any) error {
	raw, e := json.Marshal(value)
	if e != nil {
		return e
	}
	return os.WriteFile(path, raw, 0600)
}

type electronManifest struct {
	Schema   string `json:"schema_version"`
	Platform string
	Version  string
	Files    []struct {
		Path   string
		Size   int64
		SHA256 string
	}
}

func stageElectron(source, dest string) error {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return errors.New("paseo browser platform unqualified")
	}
	manifest, e := fixed[electronManifest]("paseo_electron.json")
	if e != nil || manifest.Platform != "win32-x64" || manifest.Version != "44.2.0" || manifest.Schema != "larj.paseo-electron-runtime.v1" {
		return errLayout
	}
	expect := map[string]member{}
	for _, f := range manifest.Files {
		expect[f.Path] = member{f.Size, f.SHA256}
	}
	seen := map[string]bool{}
	e = filepath.WalkDir(source, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			_, e := directory(path)
			return e
		}
		rel, e := filepath.Rel(source, path)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		if _, ok := expect[rel]; !ok {
			return errLayout
		}
		seen[rel] = true
		return nil
	})
	if e != nil || len(seen) != len(expect) {
		return errLayout
	}
	return copyRuntime(source, dest, expect)
}
func paseoSource(root string) error {
	p := hostfs.NewProbe()
	if p.Inspect(root, "chromium", "dir").Info == nil {
		return errLayout
	}
	for _, path := range p.Children(root, "chromium", 4096) {
		if strings.HasPrefix(strings.ToLower(filepath.Base(path)), ".larj-paseo-sealed-") {
			return errors.New("paseo cache installation recovery required")
		}
	}
	if len(p.Issues) != 0 {
		return errLayout
	}
	blobs := filepath.Join(root, "IndexedDB", "paseo_app_0.indexeddb.blob")
	if p.Inspect(blobs, "chromium", "").Status != "missing" {
		return errors.New("paseo external blob family unqualified")
	}
	return nil
}

type auditView struct {
	Protocol     string           `json:"schema_version"`
	Preservation string           `json:"preservationSha256"`
	Records      *int             `json:"dataRecords"`
	Wrapped      []map[string]any `json:"wrappedFiles"`
}
type browserView struct {
	Status, Mode, Origin, ValueCodec               string
	Runtime                                        map[string]string
	BeforeSHA256, ExpectedAfterSHA256, AfterSHA256 string
	SelectedBefore, SelectedAfter, TotalRecords    *int
	MutationStarted                                *bool
}

func (v browserView) qualified(mode string) bool {
	return v.Status == "verified" && v.Mode == mode && v.Origin == "paseo://app" && v.ValueCodec == "json-safe.v1" &&
		reflect.DeepEqual(v.Runtime, map[string]string{"electron": "44.2.0", "chrome": "152.0.7977.76", "node": "24.20.0"}) &&
		digestPattern.MatchString(v.BeforeSHA256) && digestPattern.MatchString(v.ExpectedAfterSHA256) && digestPattern.MatchString(v.AfterSHA256) &&
		v.SelectedBefore != nil && *v.SelectedBefore >= 0 && v.SelectedAfter != nil && *v.SelectedAfter >= 0 && v.TotalRecords != nil && *v.TotalRecords >= 0 && v.MutationStarted != nil && *v.MutationStarted == (mode == "apply")
}

// PaseoIndexedDB admits the frozen native browser distribution, audits a private
// physical LevelDB copy and checks its logical origin. It accepts only a
// database without external blobs. A requested rehearsal mutates its copy only.
func PaseoIndexedDB(c Endpoints, root, server string, agentIDs []string, rehearse bool) (receipt Receipt, err error) {
	if !idPattern.MatchString(server) {
		return receipt, errLayout
	}
	ids, e := selected(agentIDs, true)
	if e != nil {
		return receipt, e
	}
	if e = paseoSource(root); e != nil {
		return receipt, e
	}
	source := filepath.Join(root, filepath.FromSlash(paseoRelative))
	helper, e := openHelper(c, root)
	if e != nil {
		return receipt, e
	}
	defer func() {
		if e := helper.Close(); e != nil {
			receipt, err = Receipt{}, errors.Join(err, e)
		}
	}()
	temp, node := helper.dir, helper.node
	electronDir := filepath.Join(temp, "electron")
	if e = stageElectron(c.ElectronRuntime, electronDir); e != nil {
		return receipt, e
	}
	session := filepath.Join(temp, "session")
	db := filepath.Join(session, filepath.FromSlash(paseoRelative))
	before, e := snapshot(source, db)
	if e != nil {
		return receipt, e
	}
	if e = equalsSource(source, before); e != nil {
		return receipt, e
	}
	audit := func() (auditView, error) {
		var a auditView
		e := invoke(temp, node, []string{filepath.Join(temp, "idb_audit.cjs"), db}, nil, "", &a)
		if e != nil {
			return a, e
		}
		if a.Protocol != "larj.paseo-idb-audit.v1" || !digestPattern.MatchString(a.Preservation) || a.Records == nil || *a.Records < 0 || a.Wrapped == nil || len(a.Wrapped) > 0 {
			return a, errLayout
		}
		return a, nil
	}
	browser := func(mode, initial, expected string) (browserView, error) {
		var view browserView
		control, e := os.MkdirTemp(temp, "control-")
		if e != nil {
			return view, e
		}
		path := filepath.Join(control, "request.json")
		request := map[string]any{"mode": mode, "sessionPath": session, "controlPath": control, "serverId": server, "agentIds": ids, "beforeSha256": initial, "afterSha256": expected}
		if e = writeJSON(path, request); e != nil {
			return view, e
		}
		e = invoke(control, filepath.Join(electronDir, "electron.exe"), []string{filepath.Join(temp, "paseo_browser.cjs"), path}, nil, "", &view)
		if e != nil {
			return view, e
		}
		if !view.qualified(mode) {
			return view, errLayout
		}
		return view, nil
	}
	initial, e := audit()
	if e != nil {
		return receipt, e
	}
	view, e := browser("inspect", "", "")
	if e != nil {
		return receipt, e
	}
	opened, e := audit()
	if e != nil {
		return receipt, e
	}
	if opened.Preservation != initial.Preservation || *opened.Records != *initial.Records || *view.TotalRecords != *initial.Records || view.BeforeSHA256 != view.AfterSHA256 || *view.SelectedBefore != *view.SelectedAfter {
		return receipt, errors.New("paseo private open changed records")
	}
	receipt = Receipt{BeforeSHA256: view.BeforeSHA256, ExpectedAfterSHA256: view.ExpectedAfterSHA256, Selected: *view.SelectedBefore, Records: *view.TotalRecords}
	if rehearse {
		completed, e := browser("apply", view.BeforeSHA256, view.ExpectedAfterSHA256)
		if e != nil {
			return Receipt{}, e
		}
		if completed.BeforeSHA256 != view.BeforeSHA256 || completed.AfterSHA256 != view.ExpectedAfterSHA256 || *completed.SelectedBefore != receipt.Selected || *completed.SelectedAfter != 0 || *completed.TotalRecords != receipt.Records-receipt.Selected {
			return Receipt{}, errors.New("private browser transaction unverified")
		}
		cold, e := browser("inspect", "", "")
		if e != nil {
			return Receipt{}, e
		}
		coldRaw, e := audit()
		if e != nil {
			return Receipt{}, e
		}
		if cold.BeforeSHA256 != view.ExpectedAfterSHA256 || cold.AfterSHA256 != view.ExpectedAfterSHA256 || *cold.SelectedBefore != 0 || *cold.TotalRecords != *coldRaw.Records || *cold.TotalRecords != *completed.TotalRecords {
			return Receipt{}, errors.New("private browser reopen changed records")
		}
		receipt.PrivateCopyVerified = true
	}
	if e = paseoSource(root); e != nil {
		return Receipt{}, e
	}
	if e = equalsSource(source, before); e != nil {
		return Receipt{}, e
	}
	return receipt, nil
}
