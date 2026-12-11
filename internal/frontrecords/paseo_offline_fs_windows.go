package frontrecords

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

// The original v1 proofs store the raw little-endian file ID. Translate
// those approved bytes, never the identity currently sitting at the path.
func offlineDirectoryID(object doc) []any {
	raw, err := hex.DecodeString(text(object["file_id"]))
	if err != nil || len(raw) != 16 || object["directory"] != true {
		return nil
	}
	return []any{json.Number(text(object["volume"])), json.Number(hostfs.FileIDNumber([16]byte(raw)))}
}

func offlineDirectories(p doc) []any {
	w := obj(p["proof"])
	root, dir := text(w["profile"]), text(w["registry"])
	if p["schema_version"] == t3OfflineSchema {
		dir = t3Data(root)
	}
	objects := obj(w["objects"])
	dirs := []any{
		doc{"path": root, "identity": offlineDirectoryID(obj(objects[root]))},
		doc{"path": dir, "identity": offlineDirectoryID(obj(objects[dir]))},
	}
	if p["schema_version"] == t3OfflineSchema && obj(w["web_cache"]) != nil {
		cacheDir := filepath.Dir(text(obj(w["web_cache"])["database"]))
		dirs = append(dirs, doc{"path": cacheDir, "identity": offlineDirectoryID(obj(objects[cacheDir]))})
	}
	return dirs
}

func freezeOfflineDirectory(tx *hostfs.FileTransaction, proof doc, dir, action string, mark legacy.Checkpoint) error {
	f, err := tx.OpenDirectory(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	id, ok := hostfs.OpenIdentity(f)
	want := offlineDirectoryID(obj(obj(proof["objects"])[dir]))
	if !ok || !sameJSON(want, []any{id.Device, json.Number(id.File)}) {
		return errors.New("offline directory identity changed")
	}
	// Even a rolled-back rename can change the directory or parent clock.
	if err = mark(action, "mutation_started", false); err != nil {
		return err
	}
	return tx.FreezeNames(dir)
}

func offlineHandle(path string, access, sharing uint32, dir bool) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if dir {
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	h, e := windows.CreateFile(p, access, sharing, nil, windows.OPEN_EXISTING, flags, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(h), path), nil
}

func offlineHeld(f *os.File, dir, parent bool, limit int64) (doc, int64, error) {
	fail := func(e error) (doc, int64, error) { return nil, 0, e }
	h := windows.Handle(f.Fd())
	var bi windows.ByHandleFileInformation
	if e := windows.GetFileInformationByHandle(h, &bi); e != nil {
		return fail(fmt.Errorf("paseo_offline_file_info: %w", e))
	}
	if (bi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir || bi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (!dir && bi.NumberOfLinks != 1) {
		return fail(errors.New("paseo_offline_object_identity_unqualified"))
	}
	var id struct {
		Vol  uint64
		File [16]byte
	}
	if e := windows.GetFileInformationByHandleEx(h, windows.FileIdInfo, (*byte)(unsafe.Pointer(&id)), uint32(unsafe.Sizeof(id))); e != nil {
		return fail(fmt.Errorf("paseo_offline_file_id: %w", e))
	}
	var times struct {
		Created, Access, Written, Changed int64
		Attributes                        uint32
		_                                 uint32
	}
	if e := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&times)), uint32(unsafe.Sizeof(times))); e != nil {
		return fail(fmt.Errorf("paseo_offline_file_times: %w", e))
	}
	sd, e := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return fail(fmt.Errorf("paseo_offline_file_permissions: %w", e))
	}
	descriptor := sd.String()
	if descriptor == "" {
		return fail(errors.New("paseo_offline_permissions_unavailable"))
	}
	if e = hostfs.CheckStreams(f, dir); e != nil {
		return fail(fmt.Errorf("paseo_offline_%w", e))
	}
	out := doc{"file_id": hex.EncodeToString(id.File[:]), "volume": strconv.FormatUint(id.Vol, 10), "created": strconv.FormatInt(times.Created, 10), "attributes": strconv.FormatUint(uint64(bi.FileAttributes), 10), "acl_sha256": sha([]byte(descriptor)), "directory": dir}
	if !parent {
		out["changed"] = strconv.FormatInt(times.Changed, 10)
		out["written"] = strconv.FormatInt(times.Written, 10)
	}
	if dir {
		return out, 0, nil
	}
	n := int64(bi.FileSizeHigh)<<32 | int64(bi.FileSizeLow)
	if n < 0 || n > limit {
		return fail(errors.New("paseo_offline_size_limit"))
	}
	if _, e := f.Seek(0, 0); e != nil {
		return fail(e)
	}
	hh := sha256.New()
	got, e := io.Copy(hh, io.LimitReader(f, n+1))
	if e != nil || got != n {
		return fail(errors.New("paseo_offline_file_changed"))
	}
	out["bytes"] = strconv.FormatInt(n, 10)
	out["sha256"] = hex.EncodeToString(hh.Sum(nil))
	return out, n, nil
}
func offlineStat(path string, dir, parent bool, limit int64) (doc, int64, error) {
	kind := "file"
	if dir {
		kind = "dir"
	}
	if hostfs.NewProbe().Inspect(path, "offline operation", kind).Info == nil {
		return nil, 0, errors.New("paseo_offline_ordinary_file_required")
	}
	f, e := offlineHandle(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, dir)
	if e != nil {
		return nil, 0, e
	}
	defer f.Close()
	return offlineHeld(f, dir, parent, limit)
}

func offlineClosed(client, root string, bins []string) error {
	busy := errors.New(client + "_offline_writer_running")
	unknown := errors.New(client + "_offline_writer_census_unverified")
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return unknown
	}
	defer windows.CloseHandle(h)
	var row windows.ProcessEntry32
	row.Size = uint32(unsafe.Sizeof(row))
	count := 0
	for e = windows.Process32First(h, &row); e == nil; e = windows.Process32Next(h, &row) {
		count++
		if count > 10000 {
			return unknown
		}
		if row.ProcessID == uint32(os.Getpid()) {
			continue
		}
		name := strings.ToLower(windows.UTF16ToString(row.ExeFile[:]))
		if name == "" {
			return unknown
		}
		if strings.HasPrefix(name, client) || client == "t3code" && strings.HasPrefix(name, "t3 code") {
			return busy
		}
		if client == "qwenwork" && (strings.HasPrefix(name, "千问办公") || name == "qodercli.exe" || name == "qoderclicn.exe") {
			return busy
		}
		generic := slices.Contains([]string{"node", "node.exe", "deno", "deno.exe", "bun", "bun.exe", "electron", "electron.exe"}, name)
		relevant := generic
		for _, p := range bins {
			relevant = relevant || strings.EqualFold(filepath.Base(p), name)
		}
		if !relevant {
			continue
		}
		ph, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, row.ProcessID)
		if err != nil {
			return unknown
		}
		var img [32768]uint16
		size := uint32(len(img))
		err = windows.QueryFullProcessImageName(ph, 0, &img[0], &size)
		if err != nil || size == 0 {
			windows.CloseHandle(ph)
			return unknown
		}
		raw := windows.UTF16ToString(img[:size])
		for _, p := range bins {
			if strings.EqualFold(raw, p) {
				windows.CloseHandle(ph)
				return busy
			}
		}
		if generic {
			indicators := []string{client, strings.ToLower(filepath.ToSlash(root))}
			if client == "qwenwork" {
				indicators = append(indicators, "qoder-worker-runtime", "千问办公")
			}
			match, err := hostfs.ProcessCommandContains(ph, indicators)
			if err != nil || match {
				windows.CloseHandle(ph)
				if match {
					return busy
				}
				return unknown
			}
		}
		windows.CloseHandle(ph)
	}
	if count == 0 || !errors.Is(e, windows.ERROR_NO_MORE_FILES) {
		return unknown
	}
	return nil
}

// The product starts only after it owns this exclusive live PID record.
// DELETE_ON_CLOSE ties release to this exact file even after process death.
func offlinePID(root string) (*os.File, error) {
	path := filepath.Join(root, "paseo.pid")
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_READ, nil, windows.CREATE_NEW, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_DELETE_ON_CLOSE|windows.FILE_FLAG_WRITE_THROUGH, 0)
	if e != nil {
		return nil, fmt.Errorf("paseo_offline_pid_lease_unavailable: %w", e)
	}
	f := os.NewFile(uintptr(h), path)
	name, e := os.Hostname()
	if e == nil {
		e = json.NewEncoder(f).Encode(doc{"pid": os.Getpid(), "startedAt": time.Now().UTC().Format(time.RFC3339Nano), "hostname": name, "uid": 0, "listen": nil, "heartbeat": true})
	}
	if e == nil {
		e = f.Sync()
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
