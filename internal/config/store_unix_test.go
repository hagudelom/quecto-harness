//go:build unix

package config

import (
	"os"
	"testing"
)

// readOnlyStore is a store holding one rule and one MCP server whose state
// directory can no longer be written.
func readOnlyStore(t *testing.T) *Store {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	s := openStore(t)
	if err := s.AddAllow("/p", "git status"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMCP([]MCPServer{{Name: "fs", Command: "x"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.paths.Home, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(s.paths.Home, 0o700) })
	return s
}

// A rule that could not be written is not enforced, and one that could not be
// removed still is: what the store answers is what a restart would read.
func TestFailedWriteLeavesRulesAsOnDisk(t *testing.T) {
	s := readOnlyStore(t)

	if err := s.AddAllow("/p", "rm -rf"); err == nil {
		t.Fatal("a rule was written into a read-only directory")
	}
	if m, ok := s.AllowMatch("/p", "rm -rf /"); ok {
		t.Errorf("unwritten rule %q allows a command", m)
	}
	if err := s.RemoveAllow("/p", "git status"); err == nil {
		t.Fatal("a rule was removed from a read-only directory")
	}
	if _, ok := s.AllowMatch("/p", "git status"); !ok {
		t.Error("a rule still on disk stopped matching")
	}

	if err := s.AllowMCP("fs", "delete"); err == nil {
		t.Fatal("a tool was allowed in a read-only directory")
	}
	if srv, _ := s.MCPServer("fs"); srv.Allows("delete") {
		t.Errorf("unwritten tool is allowed: %v", srv.Allow)
	}
	got, err := s.SetMCP(nil)
	if err == nil {
		t.Fatal("servers were replaced in a read-only directory")
	}
	if len(got) != 1 || len(s.MCP()) != 1 {
		t.Errorf("after a failed write the store answers %v and holds %v", got, s.MCP())
	}
}
