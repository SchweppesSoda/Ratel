package native

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/refreport"
)

type server struct {
	cmd             *exec.Cmd
	input           io.WriteCloser
	output          *bufio.Scanner
	image           *os.File
	home            string
	ctx             context.Context
	timer           *time.Timer
	timeout         time.Duration
	release, cancel func()
}

type serverImage struct {
	file    *os.File
	size    int64
	release func()
}

func pinServerImage(binary string) (*serverImage, error) {
	if hostfs.Local(binary) == "" || filepath.Clean(binary) != binary {
		return nil, errors.New("native program must be a canonical absolute file")
	}
	closeDir, e := hostfs.FenceDirectory(filepath.Dir(binary))
	if e != nil {
		return nil, e
	}
	f, e := openImage(binary)
	if e != nil {
		closeDir()
		return nil, e
	}
	closeAll := func() { f.Close(); closeDir() }
	info, e := f.Stat()
	if e != nil {
		closeAll()
		return nil, e
	}
	id, observed, e := identity(binary)
	if e != nil || !os.SameFile(info, observed) || id.Size > 512<<20 {
		closeAll()
		return nil, errors.New("native runtime image identity changed")
	}

	return &serverImage{file: f, size: id.Size, release: closeAll}, nil
}

func openServer(home, binary, expected string, timeout time.Duration) (*server, error) {
	image, e := pinServerImage(binary)
	if e != nil {
		return nil, e
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(image.file, (512<<20)+1))
	if e != nil || n != image.size || expected != hex.EncodeToString(h.Sum(nil)) {
		image.release()
		return nil, errors.New("native runtime contents changed")
	}
	return image.start(home, home, timeout, "CODEX_SQLITE_HOME="+home)
}

func (image *serverImage) start(home, dir string, timeout time.Duration, extraEnv ...string) (*server, error) {
	f := image.file
	ctx, stop := context.WithCancel(context.Background())
	timer := time.AfterFunc(timeout, stop)
	cancel := func() { timer.Stop(); stop() }
	cmd := exec.CommandContext(ctx, f.Name(), "app-server", "--listen", "stdio://")
	bindImage(cmd, f)
	cmd.Dir = dir
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		if !strings.EqualFold(k, "CODEX_HOME") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Stderr = nil
	cmd.WaitDelay = time.Second
	input, e := cmd.StdinPipe()
	if e != nil {
		cancel()
		image.release()
		return nil, e
	}
	output, e := cmd.StdoutPipe()
	if e != nil {
		input.Close()
		cancel()
		image.release()
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		input.Close()
		output.Close()
		cancel()
		image.release()
		return nil, e
	}
	// Bound reads even if a grandchild inherited a copy of stdout.
	context.AfterFunc(ctx, func() { output.Close() })
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	s := &server{cmd: cmd, input: input, output: scanner, image: f, home: home, ctx: ctx, release: image.release, cancel: cancel, timer: timer, timeout: timeout}
	if e = s.request(1, "initialize", doc{"clientInfo": doc{"name": "ratel", "title": "Ratel", "version": "0.1.0"}, "capabilities": doc{}}); e == nil {
		e = s.send(doc{"method": "initialized"})
	}
	if e != nil {
		s.close()
		return nil, e
	}
	return s, nil
}
func (s *server) send(d doc) error { return json.NewEncoder(s.input).Encode(d) }
func (s *server) request(id int, method string, args doc) error {
	_, err := s.exchange(id, method, args)
	return err
}

func (s *server) exchange(id int, method string, args doc) (any, error) {
	if e := s.send(doc{"id": id, "method": method, "params": args}); e != nil {
		return nil, errors.New("native app-server request could not be written")
	}
	for messages := 0; messages < 4096 && s.output.Scan(); messages++ {
		v, e := hostfs.DecodeJSON(s.output.Bytes())
		if e != nil {
			return nil, errors.New("invalid app-server response")
		}
		m, ok := v.(doc)
		if !ok {
			return nil, errors.New("app-server response must be an object")
		}
		n, ok := m["id"].(json.Number)
		if !ok || n.String() != strconv.Itoa(id) || m["method"] != nil {
			continue
		}
		if method == "skills/list" && m["error"] != nil {
			if detail, err := refreport.PythonJSON(m["error"], false); err == nil {
				return nil, errors.New("Codex app-server rejected skills/list: " + detail)
			}
		}
		if _, ok := m["result"]; !ok || m["error"] != nil {
			return nil, errors.New("app-server returned an error or omitted its result")
		}
		if method == "initialize" {
			r, ok := m["result"].(doc)
			if !ok {
				return nil, errors.New("invalid app-server initialization")
			}
			if home, supplied := r["codexHome"]; supplied {
				original, e := observed(s.home, "dir")
				reported, re := observed(str(home), "dir")
				if e != nil || re != nil || !os.SameFile(original, reported) {
					return nil, errors.New("app-server reported another Codex home")
				}
			}
		}
		return m["result"], nil
	}
	if method == "skills/list" {
		if s.ctx.Err() != nil {
			return nil, errors.New("Timed out after 30s waiting for skills/list")
		}
		return nil, errors.New("Codex app-server exited while waiting for skills/list")
	}
	return nil, errors.New("app-server reply unavailable; recover the original operation")
}
func (s *server) close() {
	s.input.Close()
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		s.cmd.Process.Kill()
		<-done
	}
	s.cancel()
	s.release()
}
