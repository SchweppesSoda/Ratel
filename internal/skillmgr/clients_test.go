package skillmgr

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func setPolicies(t *testing.T, f *fixture, bind, python document) {
	t.Helper()
	cfg, err := readJSON(f.config)
	if err != nil {
		t.Fatal(err)
	}
	adapter := object(object(cfg["adapters"])["codex"])
	if bind != nil {
		adapter["runtimeBinding"] = bind
	}
	if python != nil {
		adapter["pythonRuntimeVerification"] = python
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	put(t, f.config, string(b))
}

func clientCall(t *testing.T, verb string, o options, code int) document {
	t.Helper()
	got, c := Run([]string{"skills", "clients", verb}, o)
	if c != code {
		t.Fatalf("skills clients %s: exit %d wanted %d: %#v", verb, c, code, got)
	}
	return object(asJSON(got))
}

func TestExplicitBindingFreshnessAndDrift(t *testing.T) {
	f := fixtureAt(t)
	f.configV3(t)
	binaryPath := filepath.Join(f.dir, "client.bin")
	put(t, binaryPath, "synthetic binary, never executed")
	setPolicies(t, f, document{"resolver": "explicit", "binaryPath": binaryPath, "homePath": f.dir, "skillsSubdir": "consumer"}, nil)
	o := with(f.o, "binding_evidence", filepath.Join(f.dir, "binding.json"))
	t.Setenv("PATH", "")
	clientCall(t, "capture-binding", o, 0)
	clientCall(t, "capture-binding", o, 3)
	put(t, binaryPath, "replacement before first approval")
	defer func() {
		if !direct(filepath.Join(f.one, "sample"), f.src) {
			t.Fatal("verification changed deployed link")
		}
	}()
	fixtureLink(t, f, f.one)
	s, err := sourceOf(f.o)
	if err != nil {
		t.Fatal(err)
	}
	verification := s.verificationPath("codex", "one", "sample")
	verify := with(with(o, "confirm_native_check", "true"), "verified_version", "1.2-fixture")
	pre, _ := os.ReadFile(verification)
	clientCall(t, "verify", verify, 3)
	post, _ := os.ReadFile(verification)
	if !bytes.Equal(pre, post) {
		t.Fatal("stale binding changed the verification")
	}
	fresh := with(o, "binding_evidence", filepath.Join(f.dir, "fresh.json"))
	clientCall(t, "capture-binding", fresh, 0)
	verify["binding_evidence"] = fresh["binding_evidence"]
	clientCall(t, "verify", verify, 0)
	stored, err := readJSON(verification)
	if err != nil {
		t.Fatal(err)
	}
	if stored["adapterId"] != "codex" || stored["skill"] != "sample" || stored["deploymentOwned"] != nil {
		t.Fatal(stored)
	}
	raw, _ := readJSON(fresh.last("binding_evidence"))
	raw["capturedAt"] = time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
	if err = atomic(fresh.last("binding_evidence"), raw); err != nil {
		t.Fatal(err)
	}
	pre, _ = os.ReadFile(verification)
	clientCall(t, "verify", verify, 3)
	post, _ = os.ReadFile(verification)
	if !bytes.Equal(pre, post) {
		t.Fatal("outdated evidence changed the verification")
	}
	call(t, "doctor", f.o, 0)
	put(t, binaryPath, "drift after verification")
	call(t, "doctor", f.o, 3)
}

func TestPythonEvidenceReadWithoutPython(t *testing.T) {
	f := fixtureAt(t)
	f.configV3(t)
	marker := filepath.Join(f.dir, "客户端", "Straße", "𝄞")
	policy := document{"status": "required", "contextId": "alpha", "contextEnvironment": document{"name": "RATEL_EXAMPLE_CONTEXT", "expected": marker, "allowUnset": false}, "pythonCommand": "python", "captureCommand": "capture from this fixture", "requiredVersion": "3.12"}
	setPolicies(t, f, nil, policy)
	t.Setenv("PATH", "")
	t.Setenv(pythonOverride, "")
	t.Setenv("RATEL_EXAMPLE_CONTEXT", marker)
	capOpts := with(f.o, "runtime_evidence", filepath.Join(f.dir, "new.json"))
	clientCall(t, "capture", capOpts, 3)
	if _, err := os.Lstat(capOpts.last("runtime_evidence")); !os.IsNotExist(err) {
		t.Fatal("missing Python created evidence")
	}
	fixtureLink(t, f, f.one)
	s, err := sourceOf(f.o)
	if err != nil {
		t.Fatal(err)
	}
	p := s.pythonPolicy("codex")
	mock := filepath.Join(f.dir, "business", "python")
	recorded := document{"schemaVersion": 1, "method": "client-native-python-probe", "adapterId": "codex", "consumerIds": []string{"codex"}, "contextId": "alpha", "policyFingerprint": p.fingerprint(), "context": document{"environmentName": "RATEL_EXAMPLE_CONTEXT", "effectiveValue": marker, "wasSet": true}, "python": document{"executable": mock, "resolvedExecutable": mock, "resolvedBy": "PATH", "version": "3.12.10", "versionInfo": []int{3, 12, 10}, "prefix": filepath.Dir(mock), "basePrefix": filepath.Dir(mock), "isVirtualEnvironment": false}, "capturedAt": time.Now().UTC().Format(time.RFC3339Nano)}
	dest := filepath.Join(f.dir, "historical.json")
	if err = atomic(dest, recorded); err != nil {
		t.Fatal(err)
	}
	o := with(with(with(f.o, "confirm_native_check", "true"), "verified_version", "fixture"), "runtime_evidence", dest)
	clientCall(t, "verify", o, 0)
	verification := s.verificationPath("codex", "one", "sample")
	pre, _ := os.ReadFile(verification)
	recorded["adapterId"] = "different"
	if err = atomic(dest, recorded); err != nil {
		t.Fatal(err)
	}
	clientCall(t, "verify", o, 3)
	after, _ := os.ReadFile(verification)
	if !bytes.Equal(pre, after) {
		t.Fatal("cross-client proof changed verification")
	}
	recorded["adapterId"] = "codex"
	recorded["capturedAt"] = time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
	if err = atomic(dest, recorded); err != nil {
		t.Fatal(err)
	}
	clientCall(t, "verify", o, 3)
	stored, _ := readJSON(verification)
	evidence := object(stored["evidence"])
	evidence["pythonRuntime"] = recorded
	if err = atomic(verification, stored); err != nil {
		t.Fatal(err)
	}
	call(t, "doctor", f.o, 0)
	if pathKey("C:\\Straße\\𝄞//") != "c:/strasse/𝄞" {
		t.Fatal("Unicode policy fingerprint normalization")
	}
}

func TestT3BindingArchiveAndProjection(t *testing.T) {
	f := fixtureAt(t)
	f.configV3(t)
	bin := filepath.Join(f.dir, "subject.bin")
	put(t, bin, "never execute this binary")
	settings := filepath.Join(f.dir, "provider.json")
	frontend := filepath.Join(f.dir, "app.asar")
	metadata := []byte(`{"version":"9.8.7"}`)
	tree, _ := json.Marshal(document{"files": document{"package.json": document{"size": len(metadata), "offset": "0"}}})
	var archive bytes.Buffer
	for _, n := range []uint32{4, uint32(len(tree) + 8), uint32(len(tree) + 4), uint32(len(tree))} {
		_ = binary.Write(&archive, binary.LittleEndian, n)
	}
	archive.Write(tree)
	archive.Write(metadata)
	put(t, frontend, archive.String())
	conf := document{"driver": "claudeAgent", "config": document{"binaryPath": bin, "homePath": f.dir, "launchArgs": []string{"--test", "带 空格"}}, "environment": document{"CLAUDE_CODE_SAFE_MODE": "1", "OTHER": "SYNTHETIC_PRIVATE_UNUSED"}}
	raw, _ := json.Marshal(document{"providerInstances": document{"only": conf}})
	put(t, settings, "\ufeff"+string(raw))
	setPolicies(t, f, document{"resolver": "t3-provider", "settingsPath": settings, "instanceId": "only", "driver": "claudeAgent", "frontendPath": frontend, "skillsSubdir": "consumer"}, nil)
	out := filepath.Join(f.dir, "t3.json")
	r := clientCall(t, "capture-binding", with(f.o, "binding_evidence", out), 0)
	evidence, _ := os.ReadFile(out)
	if bytes.Contains(evidence, []byte("SYNTHETIC_PRIVATE_UNUSED")) {
		t.Fatal("unrelated provider fields leaked")
	}
	binding := object(r["binding"])
	if object(binding["frontend"])["version"] != "9.8.7" || len(textValue(object(binding["provider"])["launchArgsSha256"])) != 64 {
		t.Fatal(binding)
	}
	conf["enabled"] = false
	raw, _ = json.Marshal(document{"providerInstances": document{"only": conf}})
	put(t, settings, string(raw))
	denied := filepath.Join(f.dir, "denied.json")
	clientCall(t, "capture-binding", with(f.o, "binding_evidence", denied), 3)
	if _, err := os.Lstat(denied); !os.IsNotExist(err) {
		t.Fatal("disabled provider emitted a binding")
	}
}

func TestCopyVerificationTracksContentAndIdentity(t *testing.T) {
	f := fixtureAt(t)
	f.configV3(t)
	t.Setenv("PATH", t.TempDir())
	body, err := os.ReadFile(filepath.Join(f.src, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(f.one, "sample")
	put(t, filepath.Join(dst, "SKILL.md"), string(body))
	manifest := filepath.Join(f.dir, "state", "manifest.json")
	put(t, manifest, "legacy evidence")
	o := with(with(f.o, "confirm_native_check", "true"), "verified_version", "fixture")
	if r := call(t, "doctor", f.o, 3); r["reason"] != "verification_missing" {
		t.Fatal(r)
	}
	clientCall(t, "verify", f.o, 3)
	clientCall(t, "verify", o, 0)
	report := call(t, "doctor", f.o, 0)
	if cli, ok := report["skillsharePath"]; !ok || cli != nil {
		t.Fatal("unexpected distribution CLI in isolated PATH", report)
	}
	if object(report["observation"])["relation"] != "identical_copy" {
		t.Fatal(report)
	}
	if err = os.Rename(dst, filepath.Join(f.dir, "saved")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dst, "SKILL.md"), string(body))
	if r := call(t, "doctor", f.o, 3); r["reason"] != "verification_mismatch" {
		t.Fatal(r)
	}
	clientCall(t, "verify", o, 0)
	put(t, filepath.Join(dst, "SKILL.md"), string(body)+"changed")
	call(t, "doctor", f.o, 3)
	clientCall(t, "verify", o, 3)
	put(t, filepath.Join(dst, "SKILL.md"), string(body))
	put(t, filepath.Join(f.one, "duplicate", "SKILL.md"), string(body))
	clientCall(t, "verify", o, 3)
	call(t, "doctor", f.o, 3)
	if b, err := os.ReadFile(manifest); err != nil || string(b) != "legacy evidence" {
		t.Fatal("verification touched legacy state")
	}
}

func TestClientRootSelectionAndSharedReader(t *testing.T) {
	f := fixtureAt(t)
	f.configV3(t)
	cfg, err := readJSON(f.config)
	if err != nil {
		t.Fatal(err)
	}
	consumers, adapters := object(cfg["consumers"]), object(cfg["adapters"])
	consumers["second"] = consumers["codex"]
	second := object(asJSON(adapters["codex"]))
	second["consumerIds"] = []string{"second"}
	second["consumerDetection"] = "second"
	adapters["second"] = second
	if err = atomic(f.config, cfg); err != nil {
		t.Fatal(err)
	}
	fixtureLink(t, f, f.one)
	fixtureLink(t, f, f.two)
	o := with(with(f.o, "confirm_native_check", "true"), "verified_version", "fixture")
	clientCall(t, "verify", o, 0)
	call(t, "doctor", f.o, 0)
	call(t, "doctor", with(f.o, "target", "second"), 3)
	call(t, "doctor", with(f.o, "mount_point", "two"), 3)
	project := with(o, "mount_point", "two")
	clientCall(t, "verify", project, 0)
	call(t, "doctor", project, 0)
	put(t, filepath.Join(f.src, "file.txt"), "updated")
	call(t, "doctor", project, 3)
	call(t, "doctor", f.o, 3)
}
