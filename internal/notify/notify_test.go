package notify

import "testing"

// Tests replay agent events; none may pop up on the developer's desktop.
func TestMutedInTests(t *testing.T) {
	if !Muted() {
		t.Fatal("notifications are not muted inside tests")
	}
}
