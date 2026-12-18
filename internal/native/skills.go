package native

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

const disableRemoteControl = "CODEX_INTERNAL_APP_SERVER_REMOTE_CONTROL_DISABLED=1"

type versionOutput struct{ text strings.Builder }

func (v *versionOutput) Write(p []byte) (int, error) {
	if len(p) > 64<<10-v.text.Len() {
		return 0, io.ErrShortBuffer
	}
	return v.text.Write(p)
}

func (image *serverImage) version(home, project string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, image.file.Name(), "--version")
	bindImage(cmd, image.file)
	cmd.Env = append(os.Environ(), "CODEX_HOME="+home, disableRemoteControl)
	cmd.Dir = project
	cmd.WaitDelay = time.Second
	var version versionOutput
	cmd.Stdout = &version
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", errors.New("Timed out after 15s waiting for Codex --version")
		}
		return "", errors.New("Codex --version failed")
	}
	return strings.TrimSpace(version.text.String()), nil
}

// ListSkills only queries the selected project. Keep the executable pinned
// across both calls so the version describes the program serving this list.
func ListSkills(home, binary, project string) (string, any, error) {
	image, err := pinServerImage(binary)
	if err != nil {
		return "", nil, err
	}
	version, err := image.version(home, project)
	if err != nil {
		image.release()
		return "", nil, err
	}
	s, err := image.start(home, project, 30*time.Second, disableRemoteControl)
	if err != nil {
		return "", nil, err
	}
	defer s.close()
	result, err := s.exchange(2, "skills/list", doc{"cwds": []string{project}, "forceReload": true})
	return version, result, err
}
