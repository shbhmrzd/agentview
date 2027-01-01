//go:build !darwin && !linux

package workspace

import (
	"hash"
	"os"
)

func writeDirectoryID(hash.Hash, os.FileInfo) bool { return false }
func openInput(*os.Root, string) (*os.File, error) { return nil, errGitUnsupported }
