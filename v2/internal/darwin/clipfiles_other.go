//go:build !darwin

package darwin

func ReadClipboardFiles() []string { return nil }
func ClipboardTypes() []string     { return nil }
