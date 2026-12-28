//go:build !linux

package scanner

import "os"

// IsMountWritable performs a best-effort permission check on non-Linux systems
// without mutating path.
func IsMountWritable(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	return info.Mode().Perm()&0o222 != 0, nil
}
