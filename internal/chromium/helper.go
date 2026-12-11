package chromium

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type bounded struct {
	data     bytes.Buffer
	max      int
	overflow bool
}

func (b *bounded) Write(raw []byte) (int, error) {
	n := len(raw)
	room := b.max - b.data.Len()
	if room < len(raw) {
		b.overflow = true
		raw = raw[:room]
	}
	_, _ = b.data.Write(raw)
	return n, nil
}
func launch(dir, exe string, args []string, input []byte, level string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = dir
	cmd.Env = []string{}
	for _, key := range []string{"SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT"} {
		if value := os.Getenv(key); value != "" {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TMPDIR", "TEMP", "TMP", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		cmd.Env = append(cmd.Env, key+"="+dir)
	}
	cmd.Env = append(cmd.Env, "PATH="+filepath.Dir(exe))
	if level != "" {
		cmd.Env = append(cmd.Env, "LARJ_LEVELDB_RUNTIME="+level)
	}
	cmd.Stdin = bytes.NewReader(input)
	buf := bounded{max: 8 << 20}
	cmd.Stdout = &buf
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if err != nil || buf.overflow {
		return nil, errors.New("chromium helper failed or exceeded its output budget")
	}
	return buf.data.Bytes(), nil
}
func invoke(dir, exe string, args []string, request any, level string, response any) error {
	var input []byte
	if request != nil {
		var e error
		input, e = json.Marshal(request)
		if e != nil || len(input) > 256<<10 {
			return errLayout
		}
		input = append(input, '\n')
	}
	out, e := launch(dir, exe, args, input, level)
	if e != nil {
		return e
	}
	var raw []byte
	for _, line := range bytes.Split(out, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) > 0 && line[0] == '{' {
			if raw != nil {
				return errLayout
			}
			raw = line
		}
	}
	if raw == nil || json.Unmarshal(raw, response) != nil {
		return errLayout
	}
	return nil
}

var nodeVersion = regexp.MustCompile("^v([0-9]+)[.][0-9]+[.][0-9]+$")

func qualifyNode(temp, node string) (proof, error) {
	p, e := ordinary(node, "", 512<<20)
	if e != nil {
		return p, e
	}
	raw, e := launch(temp, node, []string{"--version"}, nil, "")
	if e != nil {
		return p, e
	}
	match := nodeVersion.FindStringSubmatch(strings.TrimSpace(string(raw)))
	if len(match) != 2 {
		return p, errLayout
	}
	version, e := strconv.Atoi(match[1])
	if e != nil || version < 18 {
		return p, errLayout
	}
	return p, nil
}
func selected(ids []string, required bool) ([]string, error) {
	if (required && len(ids) == 0) || len(ids) > 20000 {
		return nil, errLayout
	}
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if !idPattern.MatchString(id) {
			return nil, errLayout
		}
		if !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	sort.Strings(out)
	return out, nil
}
