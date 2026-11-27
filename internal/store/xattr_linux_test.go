package store

import "testing"

func TestOnlySELinuxLabelsAreAssignedByPolicy(t *testing.T) {
	for _, name := range []string{"security.selinux", "security.capability", "security.ima", "security.other", "user.notes"} {
		if got := systemAttr(name); got != (name == "security.selinux") {
			t.Errorf("System attribute %q = %t", name, got)
		}
	}
}
