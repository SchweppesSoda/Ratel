// Command verify checks a trusted local Windows build and runs its public
// entry points with an isolated profile and empty PATH. Run at the module root.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/pe"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

const archiveName = "ratel-0.1.0-windows-amd64.zip"

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func require(ok bool, format string, args ...any) {
	if !ok {
		log.Fatalf(format, args...)
	}
}

func read(name string) []byte {
	b, err := os.ReadFile(name)
	check(err)
	return b
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

var link = regexp.MustCompile(`!?\[[^\]\n]+\]\(([^)\s]+)\)`)

func checkLinks(name string, data []byte, files map[string]string) {
	for _, match := range link.FindAllSubmatch(data, -1) {
		ref := string(match[1])
		dest, _, _ := strings.Cut(ref, "#")
		if dest == "" || strings.Contains(dest, ":") || strings.HasPrefix(dest, "//") {
			continue
		}
		dest, err := url.PathUnescape(dest)
		check(err)
		target := path.Join(path.Dir(name), dest)
		_, ok := files[target]
		require(ok && !path.IsAbs(dest), "%s: broken link %q", name, ref)
	}
}

func extract(dist, root string) map[string]string {
	archive := filepath.Join(dist, archiveName)
	sum := digest(read(archive))
	require(string(read(filepath.Join(dist, "SHA256SUMS"))) == sum+"  "+archiveName+"\n", "incorrect checksum or archive set")
	wanted := map[string]string{
		"ratel.exe": "", "README.md": "docs/windows-guide.md", "LICENSE": "LICENSE",
		"THIRD-PARTY-NOTICES.txt": "tools/ratel-dist/THIRD-PARTY-NOTICES.txt",
		"shell/ratel.ps1":         "tools/go-shell/ratel.ps1", "shell/ratel.sh": "tools/go-shell/ratel.sh",
		"share/ratel/schemas/client-model.schema.json": "internal/skillmgr/client-model.schema.json",
		"share/ratel/config/skill-targets.yaml":        "config/skill-targets.yaml",
	}
	for _, file := range strings.Fields(string(read("tools/ratel-dist/resources.txt"))) {
		require((strings.HasPrefix(file, "docs/") || strings.HasPrefix(file, "skills/")) && path.Clean(file) == file && !strings.ContainsAny(file, "\\:"), "invalid resource %q", file)
		key := "share/ratel/" + file
		_, duplicate := wanted[key]
		require(!duplicate, "duplicate resource %q", file)
		wanted[key] = file
	}
	z, err := zip.OpenReader(archive)
	check(err)
	defer z.Close()
	hashes := map[string]string{}
	for _, f := range z.File {
		name := f.Name
		source, ok := wanted[name]
		require(ok && hashes[name] == "" && f.Mode().IsRegular() && filepath.IsLocal(name), "unexpected member %q", name)
		if name == "ratel.exe" || name == "shell/ratel.sh" {
			require(f.Mode()&0111 != 0, "missing executable flag %s", name)
		}
		r, err := f.Open()
		check(err)
		b, err := io.ReadAll(r)
		check(err)
		check(r.Close())
		if strings.HasSuffix(name, ".md") {
			checkLinks(name, b, wanted)
		}
		if source != "" {
			require(bytes.Equal(b, read(source)), "resource mismatch %s", name)
		}
		dst := filepath.Join(root, name)
		check(os.MkdirAll(filepath.Dir(dst), 0700))
		check(os.WriteFile(dst, b, 0600))
		hashes[name] = digest(b)
	}
	require(len(hashes) == len(wanted), "got %d members, expected %d", len(hashes), len(wanted))
	return hashes
}

func checkBinary(exe string) {
	file, err := pe.Open(exe)
	check(err)
	defer file.Close()
	_, ok := file.OptionalHeader.(*pe.OptionalHeader64)
	require(ok && file.Machine == pe.IMAGE_FILE_MACHINE_AMD64, "expected Windows PE32+ amd64")
	info, err := buildinfo.ReadFile(exe)
	check(err)
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	require(info.Path == "github.com/SchweppesSoda/Ratel/cmd/ratel" && settings["CGO_ENABLED"] == "0" && settings["GOOS"] == "windows" && settings["GOARCH"] == "amd64", "unexpected executable build metadata")
	fmt.Println(info.GoVersion, info.Path, settings["GOOS"], settings["GOARCH"], "CGO_ENABLED=0")
}

type invocation struct {
	Args         []string
	Exit         int
	StdoutSHA256 string
}

func main() {
	log.SetFlags(0)
	require(runtime.GOOS == "windows" && len(os.Args) == 3, "usage: go run ./tools/ratel-dist/verify <local-dist> <new-proof-directory>")
	proof, err := filepath.Abs(os.Args[2])
	check(err)
	check(os.Mkdir(proof, 0700))
	root := filepath.Join(proof, "windows")
	members := extract(os.Args[1], root)
	exe := filepath.Join(root, "ratel.exe")
	checkBinary(exe)
	home := filepath.Join(proof, "隔离 profile")
	check(os.Mkdir(home, 0700))
	env := []string{"SystemRoot=" + os.Getenv("SystemRoot"), "WINDIR=" + os.Getenv("WINDIR"), "PATH="}
	for _, k := range []string{"USERPROFILE", "HOME", "LOCALAPPDATA", "APPDATA", "TEMP", "TMP", "RATEL_CHECKOUT"} {
		env = append(env, k+"="+home)
	}
	var calls []invocation
	run := func(name, input string, code int, args ...string) map[string]any {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir, cmd.Env, cmd.Stdin = home, env, strings.NewReader(input)
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		check(os.WriteFile(filepath.Join(proof, name+".out"), out.Bytes(), 0600))
		require(cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == code && diag.Len() == 0 && utf8.Valid(out.Bytes()), "%s: %v %s", name, err, diag.String())
		calls = append(calls, invocation{args, code, digest(out.Bytes())})
		if name == "version" {
			require(strings.TrimSpace(out.String()) == "0.1.0", "unexpected version %q", out.String())
			return nil
		}
		var data map[string]any
		check(json.Unmarshal(out.Bytes(), &data))
		return data
	}
	run("version", "", 0, "--version")
	desc := run("describe", "", 0, "describe", "--json")
	require(desc["version"] == "0.1.0" && desc["schema_version"] == "ratel.commands.v1", "bad command contract")
	res := run("resources", "", 0, "resources", "--json")
	share := filepath.Join(root, "share", "ratel")
	require(res["root"] == share && res["operationContract"] == filepath.Join(share, "docs", "agent-operation-contract.md") && res["clientSchema"] == filepath.Join(share, "schemas", "client-model.schema.json"), "incorrect resource roots")
	skills, _ := res["skills"].(map[string]any)
	for _, skill := range []string{"agent-management", "agent-auth-management", "skill-management"} {
		dir := filepath.Join(share, "skills", skill)
		require(skills[skill] == dir && len(read(filepath.Join(dir, "SKILL.md"))) > 0, "missing Skill %s", skill)
	}
	audit := run("skills-audit", "", 0, "skills", "audit", "--repo-root", share, "--json")
	names, _ := audit["skills"].([]any)
	require(audit["errors"] == float64(0) && len(names) == len(skills), "bundled Skill audit failed")
	inventory := func(name string, n int) {
		v := run(name, "", 0, "environment", "inventory", "--client", "codex", "--home", home, "--appdata", home, "--local-appdata", home, "--path-value", home, "--json")
		rows, ok := v["runtimes"].([]any)
		require(ok && v["schema_version"] == "larj.environment-inventory.v1" && len(rows) == n, "%s: unexpected inventory", name)
		if n == 1 {
			row, _ := rows[0].(map[string]any)
			require(row["path"] == filepath.Join(home, "codex.exe") && row["selection"] == "unknown" && row["path_status"] == "present", "incorrect runtime identity")
		}
	}
	inventory("absent", 0)
	check(os.WriteFile(filepath.Join(home, "codex.exe"), []byte("synthetic metadata only"), 0600))
	inventory("present", 1)
	request := map[string]string{"protocol": "lam.remote-records.v1", "verb": "doctor", "destination": "fixture", "client": "claude", "root": home}
	frame, err := json.Marshal(request)
	check(err)
	check(os.WriteFile(filepath.Join(proof, "worker.in"), frame, 0600))
	worker := run("worker", string(frame), 0, "remote-worker")
	require(worker["goal_status"] == "complete" && worker["manager_version"] == "0.1.0" && worker["request_sha256"] == digest(frame), "unexpected worker reply")
	rejected := run("invalid", "{}", 1, "remote-worker")
	require(rejected["goal_status"] == "blocked", "invalid worker request accepted")
	report := map[string]any{"archive": archiveName, "sha256": digest(read(filepath.Join(os.Args[1], archiveName))), "members": members, "calls": calls, "executable": exe, "environment": env}
	b, err := json.MarshalIndent(report, "", "  ")
	check(err)
	check(os.WriteFile(filepath.Join(proof, "manifest.json"), b, 0600))
	fmt.Println(len(members), "members verified;", len(calls), "isolated calls passed")
}
