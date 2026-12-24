//go:build !windows

package main

import "fmt"

// launchApp is Windows-only; other platforms have no native window here.
func launchApp(m *Manager, defConns int, defMin int64) error {
	return fmt.Errorf("native desktop GUI is only available on Windows (use -gui for the web dashboard)")
}
