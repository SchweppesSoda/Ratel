// Package gui connects a native conversation selector to the same frozen
// preview/apply routines used by the CLI. No plan crosses a shell parser.
package gui

import (
	"bufio"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

//go:embed selector.ps1
var windowsScript string

//go:embed selector.tcl
var unixScript []byte

type options = map[string][]string
type document = map[string]any
type backend func([]string, options) (any, int)

func encoded(s string) string           { return base64.StdEncoding.EncodeToString([]byte(s)) }
func field(d document, k string) string { s, _ := d[k].(string); return s }

func launch() (*exec.Cmd, func(), error) {
	noop := func() {}
	if runtime.GOOS == "windows" {
		path := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		if hostfs.NewProbe().Inspect(path, "PowerShell", "file").Info == nil {
			return nil, noop, errors.New("Windows PowerShell is unavailable")
		}
		words := utf16.Encode([]rune(windowsScript))
		buf := make([]byte, 2*len(words))
		for i, w := range words {
			binary.LittleEndian.PutUint16(buf[2*i:], w)
		}
		return exec.Command(path, "-NoLogo", "-NoProfile", "-STA", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(buf)), noop, nil
	}
	wish, e := exec.LookPath("wish")
	if e != nil {
		return nil, noop, errors.New("the desktop selector requires the Tcl/Tk wish executable and a display")
	}
	dir, e := os.MkdirTemp("", "ratel-selector-")
	if e != nil {
		return nil, noop, e
	}
	cleanup := func() { os.RemoveAll(dir) }
	path := filepath.Join(dir, "selector.tcl")
	if e = os.WriteFile(path, unixScript, 0600); e != nil {
		cleanup()
		return nil, noop, e
	}
	return exec.Command(wish, path), cleanup, nil
}

func Run(o options, errOut io.Writer) int {
	cmd, cleanup, e := launch()
	defer cleanup()
	if e != nil {
		fmt.Fprintln(errOut, "Could not open the legacy selector:", e)
		return 1
	}
	in, e := cmd.StdoutPipe()
	if e != nil {
		fmt.Fprintln(errOut, e)
		return 1
	}
	out, e := cmd.StdinPipe()
	if e != nil {
		fmt.Fprintln(errOut, e)
		return 1
	}
	cmd.Stderr = errOut
	if e = cmd.Start(); e != nil {
		fmt.Fprintln(errOut, "Could not open the legacy selector:", e)
		return 1
	}
	e = serve(in, out, o, native.Run)
	out.Close()
	if e != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if e == nil {
		e = waitErr
	}
	if e != nil {
		fmt.Fprintln(errOut, "Conversation selector closed with an error:", e)
		return 1
	}
	return 0
}

func serve(in io.Reader, out io.Writer, original options, run backend) error {
	o := maps.Clone(original)
	if o == nil {
		o = options{}
	}
	if len(o["platform"]) == 0 {
		o["platform"] = []string{"native"}
	}
	delete(o, "json")
	var scope []string
	var fingerprint string
	known := map[string]bool{}
	reply := func(kind, msg string) error { _, e := fmt.Fprintf(out, "%s\t%s\n", kind, encoded(msg)); return e }
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 256<<10)
	for scanner.Scan() {
		parts := strings.Split(strings.TrimSpace(scanner.Text()), "\t")
		var kind, message string
		switch parts[0] {
		case "QUIT":
			return nil
		case "LIST":
			scope = nil
			fingerprint = ""
			known = map[string]bool{}
			v, rc := run([]string{"records"}, o)
			d, _ := v.(document)
			if rc != 0 {
				kind = "ERROR"
				message = details(d)
				break
			}
			rows, ok := d["records"].([]document)
			if !ok {
				kind = "ERROR"
				message = "The selected provider did not return a native conversation catalog."
				break
			}
			var lines []string
			for _, row := range rows {
				id := field(row, "thread_id")
				if id == "" || known[id] {
					return errors.New("duplicate or invalid conversation ID")
				}
				known[id] = true
				s, _ := row["summary"].(document)
				label := field(s, "title")
				if label == "" {
					label = field(s, "title_preview")
				}
				cells := []string{id, label, field(s, "cwd"), field(row, "classification"), field(row, "codex_home")}
				for i, cell := range cells {
					cells[i] = encoded(cell)
				}
				lines = append(lines, strings.Join(cells, "\t"))
			}
			kind = "ROWS"
			message = strings.Join(lines, "\n")
		case "PREVIEW":
			scope = nil
			fingerprint = ""
			seen := map[string]bool{}
			for _, raw := range parts[1:] {
				b, e := base64.StdEncoding.DecodeString(raw)
				id := string(b)
				if e != nil || !known[id] || seen[id] {
					scope = nil
					break
				}
				seen[id] = true
				scope = append(scope, id)
			}
			if len(scope) == 0 {
				kind = "ERROR"
				message = "Select a conversation from the current list."
				break
			}
			q := maps.Clone(o)
			q["thread_id"] = scope
			value, rc := run([]string{"delete"}, q)
			d, _ := value.(document)
			if rc != 2 || d["confirmation_required"] != true || field(d, "plan_fingerprint") == "" {
				kind = "ERROR"
				message = details(d)
				scope = nil
				break
			}
			fingerprint = field(d, "plan_fingerprint")
			kind = "PLAN"
			// Show the exact impact returned by the immutable planner. The
			// selector never derives a broader native action from a title or cwd.
			message = details(d["selected_actions"])
		case "CANCEL":
			scope = nil
			fingerprint = ""
			kind = "STATUS"
			message = "Selection cancelled."
		case "APPLY":
			if len(parts) != 2 || parts[1] != "CLIENTS_CLOSED" || fingerprint == "" || len(scope) == 0 {
				kind = "ERROR"
				message = "Review the current selection and confirm the clients are closed."
				break
			}
			q := maps.Clone(o)
			q["thread_id"] = scope
			q["plan_fingerprint"] = []string{fingerprint}
			q["clients_closed"] = []string{"true"}
			q["yes"] = []string{"true"}
			scope = nil
			fingerprint = ""
			value, rc := run([]string{"delete"}, q)
			kind = "STATUS"
			if rc != 0 {
				kind = "ERROR"
			}
			message = details(value)
		default:
			return errors.New("invalid selector request")
		}
		if e := reply(kind, message); e != nil {
			return e
		}
	}
	return scanner.Err()
}
func details(value any) string {
	data, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		return "Could not render the selected evidence."
	}
	return string(data)
}
