//go:build !darwin

package protocol

func MarkCacheLocal(string) error { return nil }
