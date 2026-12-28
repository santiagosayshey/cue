//go:build linux

package scanner

import (
	"errors"
	"syscall"
)

const (
	statfsReadOnlyFlag = 0x1 // ST_RDONLY
	accessWriteBit     = 0x2 // W_OK
)

// IsMountWritable reports whether path appears writable by the current process
// without opening or mutating any files inside path.
func IsMountWritable(path string) (bool, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return false, err
	}
	if st.Flags&statfsReadOnlyFlag != 0 {
		return false, nil
	}
	err := syscall.Access(path, accessWriteBit)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EROFS) {
		return false, nil
	}
	return false, err
}
