package herdrrecords

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type deadlineStream interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}
type generation struct{ key, marker string }

func pyRepr(s string) string {
	q := '\''
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		q = '"'
	}
	var b strings.Builder
	b.WriteRune(q)
	for _, r := range s {
		switch {
		case r == '\\' || r == q:
			b.WriteByte('\\')
			b.WriteRune(r)
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r <= 255:
			fmt.Fprintf(&b, "\\x%02x", r)
		case r <= 0xffff:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			fmt.Fprintf(&b, "\\U%08x", r)
		}
	}
	b.WriteRune(q)
	return b.String()
}
func currentGeneration(raw string) (generation, error) {
	path := hostfs.Local(raw)
	if path == "" || filepath.Base(path) != "herdr.sock" {
		return generation{}, errors.New("live_endpoint_name_unproven")
	}
	p := hostfs.NewProbe()
	parent := p.Entry(filepath.Dir(path))
	if parent.Status == "redirected" || parent.Info != nil && !parent.Info.IsDir() {
		return generation{}, errors.New("herdr_directory_redirected")
	}
	entry := p.Entry(path)
	if entry.Status == "redirected" {
		if runtime.GOOS == "windows" {
			return generation{}, errors.New("herdr_metadata_file_redirected")
		}
		return generation{}, errors.New("live_endpoint_not_socket")
	}
	if entry.Info == nil {
		return generation{}, errors.New("live_endpoint_unavailable")
	}
	if runtime.GOOS == "windows" && !entry.Info.Mode().IsRegular() {
		return generation{}, errors.New("herdr_metadata_file_redirected")
	}
	if runtime.GOOS != "windows" && entry.Info.Mode()&os.ModeSocket == 0 {
		return generation{}, errors.New("live_endpoint_not_socket")
	}
	if !localEndpointOwner(entry.Info) {
		return generation{}, errors.New("live_endpoint_owner_unproven")
	}
	id, ok := hostfs.Identity(path, entry.Info)
	if !ok || id.Links != 1 {
		return generation{}, errors.New("live_endpoint_changed")
	}
	var marker string
	if entry.Info.Mode().IsRegular() {
		if entry.Info.Size() > 128 {
			return generation{}, errors.New("live_marker_invalid")
		}
		raw, e := hostfs.ReadMetadata(path, entry.Info, 128)
		if e != nil {
			return generation{}, errors.New("live_endpoint_changed")
		}
		marker = string(raw)
		if c := markerError(raw); c != "" {
			return generation{}, errors.New(c)
		}
	}
	var parents []string
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		v := p.Entry(dir)
		if v.Info == nil || !v.Info.IsDir() {
			return generation{}, errors.New("live_endpoint_changed")
		}
		d, ok := hostfs.Identity(dir, v.Info)
		if !ok {
			return generation{}, errors.New("live_endpoint_changed")
		}
		mode, attr := parentMode(v.Info)
		parents = append(parents, fmt.Sprintf("(%s, %d, %s, %d, %d)", pyRepr(dir), d.Device, d.File, mode, attr))
		if filepath.Dir(dir) == dir {
			break
		}
	}
	slices.Reverse(parents)
	parentTuple := strings.Join(parents, ", ")
	if len(parents) == 1 {
		parentTuple += ","
	}
	material := fmt.Sprintf("((%s), (%d, %s, %d, %d), b%s)", parentTuple, id.Device, id.File, entry.Info.Size(), entry.Info.ModTime().UnixNano(), pyRepr(marker))
	digest := sha256.Sum256([]byte(material))
	return generation{hex.EncodeToString(digest[:]), marker}, nil
}
func wireFailure(e error) error {
	if e == nil {
		return nil
	}
	var n net.Error
	if errors.Is(e, os.ErrDeadlineExceeded) || errors.As(e, &n) && n.Timeout() {
		return errors.New("live_timeout")
	}
	return errors.New("live_endpoint_unavailable")
}
func metadataRequest(raw, method string, deadline time.Time, max int, bound generation) (doc, int, error) {
	if method != "ping" && method != "session.snapshot" {
		return nil, 0, errors.New("live_method_forbidden")
	}
	if !time.Now().Before(deadline) {
		return nil, 0, errors.New("live_timeout")
	}
	if now, e := currentGeneration(raw); e != nil || now != bound {
		return nil, 0, errors.New("live_endpoint_changed")
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return nil, 0, errors.New("live_request_invalid")
	}
	requestID := "larj-" + strings.TrimPrefix(method, "session.") + "-" + hex.EncodeToString(nonce[:])
	request, _ := json.Marshal(doc{"id": requestID, "method": method, "params": doc{}})
	request = append(request, '\n')
	f, e := openEndpoint(raw, bound.marker, deadline)
	if e != nil {
		return nil, 0, e
	}
	defer f.Close()
	n, e := f.Write(request)
	if e != nil {
		return nil, 0, wireFailure(e)
	}
	if n != len(request) {
		return nil, 0, errors.New("live_request_truncated")
	}
	buf := make([]byte, 16384)
	var frame []byte
	for {
		n, e = f.Read(buf[:min(len(buf), max-len(frame)+1)])
		if n > 0 {
			frame = append(frame, buf[:n]...)
		}
		if len(frame) > max {
			return nil, 0, errors.New("live_response_limit_exceeded")
		}
		if at := bytes.IndexByte(frame, '\n'); at >= 0 {
			if at != len(frame)-1 || len(bytes.TrimSpace(frame[:at])) == 0 {
				return nil, 0, errors.New("live_framing_invalid")
			}
			break
		}
		if e != nil {
			if errors.Is(e, io.EOF) {
				return nil, 0, errors.New("live_response_truncated")
			}
			return nil, 0, wireFailure(e)
		}
		if n == 0 {
			return nil, 0, errors.New("live_response_truncated")
		}
	}
	if now, e := currentGeneration(raw); e != nil || now != bound {
		return nil, 0, errors.New("live_endpoint_changed")
	}
	if !time.Now().Before(deadline) {
		return nil, 0, errors.New("live_timeout")
	}
	if bytes.HasPrefix(frame, []byte{0xef, 0xbb, 0xbf}) {
		return nil, 0, errors.New("live_json_invalid")
	}
	v, e := hostfs.DecodeJSON(frame)
	if e != nil {
		return nil, 0, errors.New("live_json_invalid")
	}
	obj, ok := v.(doc)
	if !ok || obj["id"] != requestID {
		return nil, 0, errors.New("live_response_id_invalid")
	}
	if _, ok := obj["error"]; ok && len(obj) == 2 {
		return nil, 0, errors.New("live_api_error")
	}
	result, ok := obj["result"].(doc)
	if len(obj) != 2 || !ok {
		return nil, 0, errors.New("live_response_shape_invalid")
	}
	return result, len(frame), nil
}
