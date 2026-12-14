package engine

import (
	"os"
	"path/filepath"

	"github.com/whoisGray/vpnban/internal/workers"
)

// Use RAM-backed storage on OpenWrt to avoid repeated writes to router flash.
func cacheBase() (string, error) {
	if workers.IsOpenWrt() {
		return filepath.Join(os.TempDir(), "vpnban-cache"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cache", "nordike"), nil
}
