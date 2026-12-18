package frontrecords

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"unsafe"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

type offlinePublication struct{ error }

func stageOfflineBytes(file *os.File, data []byte) error {
	n, e := file.Write(data)
	if e != nil {
		return e
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return file.Sync()
}

func publishOfflinePlan(canonical, requested, root string, p, ch doc) error {
	return legacy.PublishOfflinePlan(canonical, requested, p, func() error { return legacy.AcceptBatch(root, ch) })
}

func offlineMarker(p doc) (string, doc, error) {
	path, e := legacy.PlanLocation(text(p["operation_id"]), "")
	if e != nil {
		return "", nil, e
	}
	if p["schema_version"] == buddyOfflineSchema {
		return path + ".workbuddy-commit", doc{"schema": "ratel.workbuddy-offline-commit.v1", "plan_sha256": p["plan_sha256"], "operation_id": p["operation_id"]}, nil
	}
	if p["schema_version"] == t3OfflineSchema {
		return path + ".t3code-commit", doc{"schema": "ratel.t3code-offline-commit.v1", "plan_sha256": p["plan_sha256"], "operation_id": p["operation_id"], "image_sha256": obj(obj(p["proof"])["image"])["sha256"]}, nil
	}
	body := doc{"schema": "ratel.paseo-offline-commit.v1", "plan_sha256": p["plan_sha256"], "operation_id": p["operation_id"], "record_id": obj(p["proof"])["selected"]}
	return path + ".paseo-commit", body, nil
}

func offlineReceiptID(f *os.File) (string, error) {
	h := windows.Handle(f.Fd())
	var basic windows.ByHandleFileInformation
	if e := windows.GetFileInformationByHandle(h, &basic); e != nil {
		return "", e
	}
	if basic.NumberOfLinks != 1 || basic.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return "", errors.New("paseo_offline_receipt_not_ordinary")
	}
	var id struct {
		Volume uint64
		File   [16]byte
	}
	if e := windows.GetFileInformationByHandleEx(h, windows.FileIdInfo, (*byte)(unsafe.Pointer(&id)), uint32(unsafe.Sizeof(id))); e != nil {
		return "", e
	}
	return fmt.Sprint(id.Volume) + "-" + hex.EncodeToString(id.File[:]), nil
}

// Killing the process immediately after commit can precede the checkpoint
// in the shared journal. Each independently bound file then establishes the
// positive fact. Completion requires both original files and the physical scan.
func stageOfflineProof(tx *hostfs.FileTransaction, path string, body doc) error {
	marker, e := tx.NewPrivateFile(path)
	if e != nil {
		return e
	}
	defer marker.Close()
	fact, e := tx.NewPrivateFile(path + ".fact")
	if e != nil {
		return e
	}
	defer fact.Close()
	markerID, e := offlineReceiptID(marker)
	if e != nil {
		return e
	}
	factID, e := offlineReceiptID(fact)
	if e != nil {
		return e
	}
	body["receipt_id"], body["fact_id"] = markerID, factID
	data := python(body, false)
	if e = stageOfflineBytes(marker, data); e != nil {
		return e
	}
	return stageOfflineBytes(fact, data)
}

func checkOfflineProof(path string, expected doc, role string) (doc, error) {
	if hostfs.NewProbe().Inspect(path, "offline receipt", "file").Info == nil {
		return nil, errors.New("paseo_offline_commit_receipt_unavailable")
	}
	f, e := offlineHandle(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, false)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	id, e := offlineReceiptID(f)
	if e != nil {
		return nil, e
	}
	raw, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil || len(raw) > 8192 {
		return nil, errors.New("paseo_offline_commit_receipt_invalid")
	}
	decoded, e := hostfs.DecodeJSON(raw)
	if e != nil {
		return nil, errors.New("paseo_offline_commit_receipt_invalid")
	}
	got := obj(decoded)
	if len(got) != len(expected)+2 || got[role] != id || text(got["receipt_id"]) == "" || text(got["fact_id"]) == "" || got["receipt_id"] == got["fact_id"] || string(raw) != string(python(got, false)) {
		return nil, errors.New("paseo_offline_commit_receipt_changed")
	}
	for key, item := range expected {
		if text(got[key]) != text(item) {
			return nil, errors.New("paseo_offline_commit_binding_changed")
		}
	}
	return got, nil
}
func offlineCommitted(p doc) (bool, error) {
	path, body, e := offlineMarker(p)
	if e != nil {
		return false, e
	}
	if hostfs.NewProbe().Entry(path).Status == "missing" && hostfs.NewProbe().Entry(path+".fact").Status == "missing" {
		return false, nil
	}
	a, one := checkOfflineProof(path, body, "receipt_id")
	b, two := checkOfflineProof(path+".fact", body, "fact_id")
	if one != nil || two != nil || !sameJSON(a, b) {
		return one == nil || two == nil, errors.New("paseo_offline_original_receipt_pair_unverified")
	}
	return true, nil
}
