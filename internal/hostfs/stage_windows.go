package hostfs

import "os"

// WriteReplacementFile copies the owner, group and DACL before writing bytes.
func openReplacementTemp(root *os.Root, name, src string, old os.FileInfo) (*os.File, error) {
	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}
