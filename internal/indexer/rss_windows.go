//go:build windows

package indexer

import "os"

func peakRSS(*os.ProcessState) int64 { return 0 }
