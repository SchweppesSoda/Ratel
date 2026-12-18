package maintenance

import "os"

// VerifyHeldFile verifies identity, permissions, size, time and SHA under an
// existing exclusive Win32 file handle.
func VerifyHeldFile(file *os.File, proof map[string]any) error { return heldProof(file, proof) }

// DisposeHeldFile marks only the verified open file for deletion on close.
func DisposeHeldFile(file *os.File, proof map[string]any) error {
	l := leases{handles: map[string]*os.File{value(proof["path"]): file}}
	return l.dispose(proof)
}
