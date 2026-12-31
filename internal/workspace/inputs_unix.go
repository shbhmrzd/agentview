//go:build darwin || linux

package workspace

import (
	"encoding/binary"
	"hash"
	"os"
	"syscall"
)

func writeDirectoryID(h hash.Hash, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(stat.Dev)))
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(stat.Ino)))
	return true
}

func openInput(root *os.Root, path string) (*os.File, error) {
	return root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
