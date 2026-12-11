package skillmgr

import (
	"fmt"
	"io"
	"strings"
)

// RunCLI returns a result for the command's JSON encoder, or nil when the
// legacy text view has already written the result to the supplied streams.
func RunCLI(words []string, args map[string][]string, out, errOut io.Writer, jsonErrors bool) (any, int) {
	o := options(args)
	machine := o.last("format") == "json"
	verb := words[len(words)-1]
	result, status := Run(words, args)
	doc := object(result)
	if msg, ok := doc["error"].(string); ok {
		fmt.Fprintln(errOut, "ERROR:", msg)
		if machine || jsonErrors {
			return result, status
		}
		return nil, status
	}
	// The frozen capture-binding contract always publishes JSON on success.
	if machine || verb == "capture-binding" {
		return result, status
	}
	switch verb {
	case "explain":
		RenderExplanation(out, errOut, doc)
	case "audit":
		showAudit(out, doc)
	case "doctor":
		fmt.Fprintf(out, "Client %s | skill=%s | status=%s | mount=%s | root=%s\n", doc["adapter"], doc["skill"], doc["status"], doc["mountPoint"], doc["root"])
		if reason, ok := doc["reason"].(string); ok {
			fmt.Fprintln(out, "Evidence:", reason)
		}
	case "detect":
		for _, r := range doc["consumers"].([]document) {
			fmt.Fprintf(out, "[%s] %s | %s\n", r["state"], r["id"], r["details"])
		}
	case "capture":
		fmt.Fprintln(out, "Python runtime evidence written:", doc["runtimeEvidence"])
		fmt.Fprintln(out, "Validated for adapter:", doc["adapter"])
		fmt.Fprintln(out, "System Python:", doc["systemPython"])
	case "verify":
		for _, r := range doc["verified"].([]document) {
			fmt.Fprintf(out, "[VERIFIED] %s | mount=%s | version=%s | root=%s\n", r["adapter"], r["mountPoint"], r["verifiedVersion"], r["root"])
		}
	case "recover":
		fmt.Fprintf(out, "Transaction %s: %s\n", doc["transactionId"], doc["status"])
		for _, r := range doc["steps"].([]document) {
			fmt.Fprintf(out, "%s | %s | %s\n", r["result"], r["action"], r["path"])
		}
		fmt.Fprintln(out, "Review ID:", doc["planId"])
	}
	return nil, status
}

func showAudit(out io.Writer, report document) {
	skills := listStrings(report["skills"])
	fmt.Fprintf(out, "Audit skills (%d): %s\n", len(skills), strings.Join(skills, ", "))
	for _, i := range report["issues"].([]document) {
		fmt.Fprintf(out, "  [%s] %s | %s | %s | %s\n", strings.ToUpper(textValue(i["severity"])), i["code"], i["skill"], i["path"], i["message"])
	}
	fmt.Fprintf(out, "Audit: errors=%v warnings=%v\n", report["staticErrors"], report["warnings"])
}
