//go:build !darwin || !cgo

package menubar

func setStatus(string, string, string) {}
func hideStatus()                      {}
func setDock(string)                   {}
