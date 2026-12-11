package environment

import (
	"fmt"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"io"
	"strings"
	"unicode"
)

func Doctor(report Row) string {
	status := "no_issues_observed"
	if report["coverage"].(Row)["status"] == "partial" {
		status = "inconclusive"
	}
	for _, f := range report["findings"].([]Row) {
		if f["severity"] == "error" {
			return "error"
		}
		if f["severity"] == "warning" {
			status = "attention"
		}
	}
	return status
}
func Render(w io.Writer, r Row) {
	safe := func(v any, fallback string) string {
		if v == nil || v == "" {
			return fallback
		}
		var sb strings.Builder
		for _, c := range fmt.Sprint(v) {
			if unicode.IsControl(c) || unicode.In(c, unicode.Cf, unicode.Zl, unicode.Zp) {
				fmt.Fprintf(&sb, "\\u%04x", c)
			} else {
				sb.WriteRune(c)
			}
		}
		return sb.String()
	}
	if r["status"] != nil {
		fmt.Fprintln(w, "Agent environment diagnosis —", r["status"])
	} else {
		fmt.Fprintln(w, "Agent environment inventory")
	}
	fmt.Fprintln(w, "Observed at ", r["observed_at"])
	fmt.Fprintln(w, "\nDiscovery roots")
	for _, k := range []string{"user_home", "appdata", "local_appdata"} {
		fmt.Fprintf(w, "  %s  %s\n", k, safe(r["roots"].(Row)[k], "unknown"))
	}
	fmt.Fprintln(w, "\nRuntimes")
	rs := r["runtimes"].([]Row)
	if len(rs) == 0 {
		fmt.Fprintln(w, "  No runtimes observed in scope")
	}
	for _, v := range rs {
		fmt.Fprintf(w, "  %s / %s  %s [%s]\n    %s [%s]\n    ID %s · selection %s\n", v["client"], v["engine"], safe(v["version"], "unknown version"), v["version_source"], safe(v["path"], ""), v["path_status"], v["id"], v["selection"])
	}
	fmt.Fprintln(w, "\nConfiguration and storage bindings")
	bs := r["bindings"].([]Row)
	if len(bs) == 0 {
		fmt.Fprintln(w, "  No bindings observed in scope")
	}
	for _, v := range bs {
		fmt.Fprintf(w, "  %s / %s  %s [%s]\n    ID %s · runtime %s · selection %s\n", v["client"], v["engine"], safe(v["store_path"], "unknown path"), v["store_status"], v["id"], safe(v["executable_id"], "unknown"), v["selection"])
	}
	fmt.Fprintln(w, "\nFindings")
	fs := r["findings"].([]Row)
	if len(fs) == 0 {
		fmt.Fprintln(w, "  No findings in scope")
	}
	for _, v := range fs {
		fmt.Fprintf(w, "  [%s] %s  %s\n", v["severity"], v["code"], v["message"])
		if ids := v["affected_ids"].([]string); len(ids) > 0 {
			fmt.Fprintln(w, "    Related IDs ", strings.Join(ids, ", "))
		}
		fmt.Fprintln(w, "   ", v["suggestion"])
	}
	cov := r["coverage"].(Row)
	fmt.Fprintf(w, "\nCoverage  %s\n  Clients  %s\n", cov["status"], strings.Join(cov["clients"].([]string), ", "))
	for _, i := range cov["issues"].([]hostfs.Issue) {
		path := ""
		if i.Path != nil {
			path = *i.Path
		}
		fmt.Fprintf(w, "  [%s] %s  %s\n", i.Code, i.Probe, safe(path, ""))
	}
	for _, line := range limits {
		fmt.Fprintln(w, " ", line)
	}
}
