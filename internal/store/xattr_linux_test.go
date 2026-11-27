package store

import "testing"

func TestFileCapabilitiesKeepTheSource(t *testing.T) {
	if systemAttr("security.capability") {
		t.Fatal("File capabilities were treated as copied")
	}
}
