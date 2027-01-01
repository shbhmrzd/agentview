//go:build !darwin && !linux

package checkledger

import "os"

func owned(os.FileInfo) bool { return false }
