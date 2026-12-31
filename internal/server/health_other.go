//go:build windows

package server

// diskFree is not reported on Windows; the metric is omitted there.
func diskFree(path string) (uint64, bool) {
	return 0, false
}
