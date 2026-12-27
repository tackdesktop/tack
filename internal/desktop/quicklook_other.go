//go:build !darwin || !cgo

package desktop

// HasQuickLook is whether QuickLook shows anything here.
const HasQuickLook = false

// QuickLook is macOS' preview panel; elsewhere there's none.
func QuickLook(string) {}
