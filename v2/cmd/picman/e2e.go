//go:build e2e && !mygo_noinspector

package main

// Only test builds opt into MyGo's local UI driver.
import _ "github.com/egoist/mygo/plugins/automation"
