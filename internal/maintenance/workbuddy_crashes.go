package maintenance

import (
	"errors"
	"path"
	"regexp"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const wbCrashDir = "logs/Crash-Log"
const wbCursor = wbCrashDir + "/.processed-crashes.json"
const wbDiscardGroup = "user_explicitly_discarded_crash_diagnostics"

var wbReport = regexp.MustCompile(`^logs/Crash-Log/crash-report-[a-z-]+-\d+-\d{8}T\d{6}\.json$`)

func (r *review) wbProcessed() (object, error) {
	doc, err := r.objectFile(wbCursor, smallBudget)
	if err != nil {
		return nil, err
	}
	counts, ok := doc["files"].(object)
	if len(doc) != 1 || !ok {
		return nil, errValue
	}
	for _, v := range counts {
		n, ok := integer(v)
		if !ok || n < 0 {
			return nil, errValue
		}
	}
	return counts, nil
}

func (r *review) wbCrashReport(rel string, raw []byte) (string, error) {
	decoded, err := hostfs.DecodeJSON(raw)
	if err != nil {
		return "", err
	}
	report, _ := decoded.(object)
	entries, ok := report["entries"].([]any)
	_, pid := integer(report["pid"])
	_, dropped := integer(report["droppedCount"])
	if !ok || !pid || !dropped || len(report) != 9 || !r.wbOldStamp(value(report["launchedAt"])) ||
		!wbStrings(report, "processName", "platform", "arch", "appVersion") || mapValue(report["versions"]) == nil {
		return wbUnverified, nil
	}
	for _, v := range entries {
		row := mapValue(v)
		if !r.wbOldStamp(value(row["timestamp"])) {
			return wbUnverified, nil
		}
		for _, k := range []string{"type", "errorName", "errorMessage"} {
			if _, ok := row[k]; !ok {
				return wbUnverified, nil
			}
		}
	}
	counts, err := r.wbProcessed()
	if errors.Is(err, errValue) {
		return wbUnverified, nil
	}
	if err != nil {
		return "", err
	}
	done, known := integer(counts[path.Base(rel)])
	if !slices.Contains(r.discard, rel) && (!known || done < int64(len(entries))) {
		return "crash_entries_pending_native_processing", nil
	}
	if r.proofs != nil && !slices.Contains(r.discard, wbCursor) {
		r.proofs.deps[rel] = []string{wbCursor}
	}
	return wbQualified, nil
}

// A cursor reset would make surviving reports eligible for upload again.
// It needs every member explicitly authorized, even if already processed.
func (r *review) wbDiscard() error {
	if len(r.discard) == 0 {
		return nil
	}
	if r.p.client != "workbuddy" || len(r.cats) != 1 || !r.want("logs") {
		return errors.New("diagnostic_discard_requires_workbuddy_logs")
	}
	for _, rel := range r.discard {
		if rel != wbCursor && !wbReport.MatchString(rel) {
			return errors.New("diagnostic_discard_scope_unqualified")
		}
		self, chain, err := r.identities(rel)
		if err != nil {
			return err
		}
		if r.ancestors[self] || slices.Contains(r.excluded, rel) || slices.ContainsFunc(chain, func(id fileKey) bool { return r.selected[id] }) {
			return errors.New("diagnostic_discard_conflicts_with_retention")
		}
		if self.number == "" {
			return errors.New("diagnostic_discard_target_missing")
		}
	}
	if !slices.Contains(r.discard, wbCursor) {
		return nil
	}
	current, err := names(r.p.root, wbCrashDir)
	if err != nil {
		return err
	}
	for i, name := range current {
		current[i] = wbCrashDir + "/" + name
	}
	if !slices.Equal(sortedSet(current), r.discard) {
		return errors.New("diagnostic_cursor_requires_all_reports_explicitly_discarded")
	}
	if _, err = r.wbProcessed(); err != nil || !r.aged(wbCursor) {
		return errors.New("diagnostic_cursor_unqualified")
	}
	for _, rel := range r.discard {
		if rel == wbCursor {
			continue
		}
		if why, err := r.wbDiagnostic(rel); err != nil || why != wbQualified {
			return errors.New("diagnostic_discard_scope_unqualified")
		}
	}
	r.add(wbCrashDir, "logs", "eligible_for_plan", wbDiscardGroup)
	return nil
}

func wbFreezeGroup(root string, report object, c *capture, files, dirs []object) error {
	scope := stringValues(report["discard_diagnostics"])
	if len(dirs) != 1 || len(files) != len(scope) {
		return errors.New("maintenance_qualification_membership_changed")
	}
	for _, f := range files {
		rel := value(f["path"])
		if c.files[rel] == nil || !slices.Contains(scope, rel) {
			return errors.New("maintenance_qualification_membership_changed")
		}
	}
	p, err := checked(root, "logs")
	if err != nil {
		return err
	}
	_, id, err := plain(p)
	if err != nil {
		return err
	}
	// Even a rolled-back NTFS membership lease can touch the parent clock.
	report["approved_directory_metadata"] = []object{
		{"path": "logs", "identity": jsonID(id), "reason": "hold crash queue membership, including parent timestamps on rollback"},
		{"path": wbCrashDir, "identity": dirs[0]["identity"], "reason": "dispose the exact crash reports and processing cursor in one transaction"},
	}
	return nil
}

func (o *operation) wbDirectories() error {
	for _, d := range maps(o.evidence["approved_directory_metadata"]) {
		rel := value(d["path"])
		p, err := checked(o.root, rel)
		if err != nil {
			return err
		}
		info, id, err := plain(p)
		if err != nil || !info.IsDir() || !eq(jsonID(id), d["identity"]) {
			return errors.New("maintenance_directory_changed")
		}
	}
	return nil
}
