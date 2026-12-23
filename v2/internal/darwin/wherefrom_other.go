//go:build !darwin

package darwin

func SetWhereFroms(path string, urls ...string) error { return nil }
func WhereFroms(path string) []string                 { return nil }
func CopyWhereFroms(src, dst string) error            { return nil }
