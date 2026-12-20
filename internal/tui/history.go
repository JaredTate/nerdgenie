package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// loadInputHistory reads persisted terminal prompt history from disk, ignoring
// missing or unreadable files so startup never fails over history.
func loadInputHistory(path string) []string {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	entries := []string{}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil
	}
	if len(entries) > maxHistoryEntries {
		entries = entries[len(entries)-maxHistoryEntries:]
	}
	return entries
}

// saveInputHistory writes the newest prompt history entries atomically so Up
// arrow recalls previous messages even after restarting Nerd Genie.
func saveInputHistory(path string, entries []string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	if len(entries) > maxHistoryEntries {
		entries = entries[len(entries)-maxHistoryEntries:]
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return
	}
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return
	}
	tempPath := path + ".tmp"
	if err := os.WriteFile(tempPath, encoded, 0o600); err != nil {
		return
	}
	_ = os.Rename(tempPath, path)
}
