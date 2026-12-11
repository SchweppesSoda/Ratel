package skillmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/pytext"
)

const pythonOverride = "WORK_SKILLS_SYSTEM_PYTHON"

type runtimePolicy struct {
	id, context, env, expected, command, version string
	allowUnset                                   bool
	consumers                                    []string
}

func (s *source) pythonPolicy(id string) *runtimePolicy {
	a := object(object(s.raw["adapters"])[id])
	p := object(a["pythonRuntimeVerification"])
	if p == nil {
		return nil
	}
	c := object(p["contextEnvironment"])
	allow, _ := c["allowUnset"].(bool)
	return &runtimePolicy{id: id, context: textValue(p["contextId"]), env: textValue(c["name"]), expected: s.bindingPath(c, "expected"), command: strings.TrimSpace(textValue(p["pythonCommand"])), version: textValue(p["requiredVersion"]), allowUnset: allow, consumers: listStrings(asJSON(a["consumerIds"]))}
}

func pathKey(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	return pytext.Casefold(strings.TrimRight(p, "/"))
}

func (p *runtimePolicy) fingerprint() string {
	b, _ := asciiJSON(document{"adapterId": p.id, "consumerIds": p.consumers, "contextId": p.context, "contextEnvironment": p.env, "expectedContext": pathKey(p.expected), "allowUnsetContext": p.allowUnset, "pythonCommand": p.command, "requiredVersion": p.version})
	return hashBytes(b)
}

func evidenceTime(s string, fresh bool) error {
	t, e := time.Parse(time.RFC3339Nano, strings.Replace(s, " ", "T", 1))
	if e != nil {
		return errors.New("capturedAt must be a timezone-aware ISO-8601 timestamp")
	}
	if fresh {
		age := time.Since(t)
		if age < 0 {
			return errors.New("runtime evidence capturedAt is in the future")
		}
		if age > 24*time.Hour {
			return fmt.Errorf("runtime evidence is stale (%.0fs old; maximum 86400s)", age.Seconds())
		}
	}
	return nil
}

var absoluteDrive = regexp.MustCompile(`^[A-Za-z]:[/\\]`)

func absoluteRuntimePath(s string) bool {
	return strings.HasPrefix(s, "/") || absoluteDrive.MatchString(s) || (strings.HasPrefix(s, "\\\\") && len(strings.Split(strings.Trim(s, "\\"), "\\")) >= 2)
}

func (p *runtimePolicy) validate(d document, fresh bool) error {
	var issues []string
	if !same(d["schemaVersion"], 1) {
		issues = append(issues, "schemaVersion must be 1")
	}
	if d["method"] != "client-native-python-probe" {
		issues = append(issues, "method must be client-native-python-probe")
	}
	if d["adapterId"] != p.id {
		issues = append(issues, "evidence belongs to a different adapter")
	}
	if !same(d["consumerIds"], p.consumers) {
		issues = append(issues, "evidence consumerIds do not exactly match this adapter")
	}
	if d["contextId"] != p.context {
		issues = append(issues, "evidence contextId does not match this adapter; cross-client evidence is invalid")
	}
	if d["policyFingerprint"] != p.fingerprint() {
		issues = append(issues, "evidence policyFingerprint does not match the current adapter policy")
	}
	ctx := object(d["context"])
	if ctx["environmentName"] != p.env {
		issues = append(issues, "context environmentName does not match the adapter policy")
	}
	if pathKey(textValue(ctx["effectiveValue"])) != pathKey(p.expected) {
		issues = append(issues, "context effectiveValue does not identify this adapter's client context")
	}
	if set, ok := ctx["wasSet"].(bool); !ok {
		issues = append(issues, "context wasSet must be boolean")
	} else if !set && !p.allowUnset {
		issues = append(issues, "context did not supply required environment marker "+p.env)
	}
	subject := object(d["python"])
	for _, key := range []string{"executable", "resolvedExecutable", "prefix", "basePrefix"} {
		v := textValue(subject[key])
		if !absoluteRuntimePath(v) {
			issues = append(issues, "python."+key+" must be an absolute path")
		}
		padded := "/" + strings.Trim(pathKey(v), "/") + "/"
		for _, part := range []string{".workbuddy", "workbuddy", ".cache/codex-runtimes", "codex-runtimes", ".codex", "cindyglobal/codex", "codex-home", ".work-skills-runtime"} {
			if strings.Contains(padded, "/"+part+"/") {
				issues = append(issues, "python."+key+" is inside forbidden private runtime "+part)
				break
			}
		}
	}
	if pathKey(textValue(subject["executable"])) != pathKey(textValue(subject["resolvedExecutable"])) {
		issues = append(issues, "python.executable does not match python.resolvedExecutable")
	}
	if pathKey(textValue(subject["prefix"])) != pathKey(textValue(subject["basePrefix"])) {
		issues = append(issues, "python prefix/basePrefix indicate a virtual environment")
	}
	if subject["isVirtualEnvironment"] != false {
		issues = append(issues, "python.isVirtualEnvironment must be false")
	}
	vals, _ := asJSON(subject["versionInfo"]).([]any)
	parts := []string{}
	for _, v := range vals {
		num, ok := v.(json.Number)
		if !ok {
			break
		}
		if _, e := num.Int64(); e != nil {
			break
		}
		parts = append(parts, num.String())
	}
	if len(vals) != 3 || len(parts) != 3 {
		issues = append(issues, "python.versionInfo must contain three integers")
	} else {
		series, version := strings.Join(parts[:2], "."), strings.Join(parts, ".")
		if series != p.version {
			issues = append(issues, "python.versionInfo must be "+p.version+".x, observed "+version)
		}
		if subject["version"] != version {
			issues = append(issues, "python.version does not match python.versionInfo")
		}
	}
	if err := evidenceTime(textValue(d["capturedAt"]), false); err != nil {
		issues = append(issues, err.Error())
	}
	if len(issues) > 0 {
		return errors.New(strings.Join(issues, "\n- "))
	}
	return evidenceTime(textValue(d["capturedAt"]), fresh)
}

type boundedOutput struct{ bytes.Buffer }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 64<<10 {
		return 0, errors.New("Python runtime identity response exceeds 64 KiB")
	}
	return b.Buffer.Write(p)
}

// The only code run in the selected client interpreter reads its own runtime
// identity. Go owns validation, evidence encoding and all filesystem writes.
const identityProbe = "import sys, json; print(json.dumps([sys.executable, list(sys.version_info[:3]), sys.prefix, sys.base_prefix]))"

var percentVariable = regexp.MustCompile(`%([A-Za-z_][A-Za-z0-9_]*)%`)

func overridePath(raw string) string {
	v := os.ExpandEnv(expandPath(strings.Trim(raw, "\""), "", ""))
	return percentVariable.ReplaceAllStringFunc(v, func(m string) string {
		if x, ok := os.LookupEnv(m[1 : len(m)-1]); ok {
			return x
		}
		return m
	})
}

func resolveProbe() (string, string, error) {
	raw := strings.TrimSpace(os.Getenv(pythonOverride))
	name := "python"
	if raw != "" {
		name = overridePath(raw)
	}
	path, e := exec.LookPath(name)
	if e != nil && raw != "" && filepath.IsAbs(name) {
		if st, se := os.Stat(name); se == nil && st.Mode().IsRegular() {
			path, e = name, nil
		}
	}
	if e != nil {
		if raw != "" {
			return "", "", fmt.Errorf("%s does not resolve to an executable: %s", pythonOverride, raw)
		}
		return "", "", errors.New("system Python was not found on PATH; install Python 3.12 or set WORK_SKILLS_SYSTEM_PYTHON to its python executable")
	}
	actual, e := resolve(path)
	if raw != "" {
		return actual, name, e
	}
	return actual, "", e
}

func (p *runtimePolicy) capture(executable, override string) (document, error) {
	rawctx := strings.TrimSpace(os.Getenv(p.env))
	set := rawctx != ""
	if !set && !p.allowUnset {
		return nil, fmt.Errorf("%s must be set by the %s client context", p.env, p.context)
	}
	ctxval := first(rawctx, p.expected)
	if pathKey(ctxval) != pathKey(p.expected) {
		return nil, fmt.Errorf("%s identifies a different client context: %s", p.env, ctxval)
	}
	resolved, by := override, pythonOverride
	if override == "" {
		path, e := exec.LookPath(p.command)
		if e != nil {
			return nil, fmt.Errorf("unable to resolve %q from the client context", p.command)
		}
		resolved, by = path, "PATH"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-I", "-B", "-c", identityProbe)
	// The parent may itself be in a virtual environment. Start from the
	// selected process and let sys.prefix/base_prefix describe it.
	cmd.Env = []string{}
	for _, item := range os.Environ() {
		k, _, _ := strings.Cut(item, "=")
		if !slices.Contains([]string{"PYTHONHOME", "PYTHONPATH", "VIRTUAL_ENV", "__PYVENV_LAUNCHER__"}, strings.ToUpper(k)) {
			cmd.Env = append(cmd.Env, item)
		}
	}
	var response boundedOutput
	cmd.Stdout = &response
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("Python runtime evidence capture timed out after 60s")
		}
		return nil, fmt.Errorf("Could not obtain runtime identity from the selected Python: %w", err)
	}
	val, err := hostfs.DecodeJSON(response.Bytes())
	if err != nil {
		return nil, errors.New("Python runtime identity response is invalid")
	}
	fields, ok := val.([]any)
	if !ok || len(fields) != 4 {
		return nil, errors.New("Python runtime identity response is invalid")
	}
	nums, ok := fields[1].([]any)
	if !ok || len(nums) != 3 {
		return nil, errors.New("Python runtime version is invalid")
	}
	parts := []string{}
	for _, n := range nums {
		num, ok := n.(json.Number)
		if !ok {
			return nil, errors.New("Python runtime version is invalid")
		}
		i, e := num.Int64()
		if e != nil {
			return nil, e
		}
		parts = append(parts, strconv.FormatInt(i, 10))
	}
	d := document{"schemaVersion": 1, "method": "client-native-python-probe", "adapterId": p.id, "consumerIds": p.consumers, "contextId": p.context, "policyFingerprint": p.fingerprint(), "context": document{"environmentName": p.env, "effectiveValue": ctxval, "wasSet": set}, "python": document{"executable": fields[0], "resolvedExecutable": resolved, "resolvedBy": by, "version": strings.Join(parts, "."), "versionInfo": nums, "prefix": fields[2], "basePrefix": fields[3], "isVirtualEnvironment": false}, "capturedAt": time.Now().UTC().Format(time.RFC3339Nano)}
	return d, p.validate(d, false)
}
