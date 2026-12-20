package server

import "testing"

func TestAutoTitleMayReplace(t *testing.T) {
	for _, current := range []string{"", "new conversation", "First message preview"} {
		if !autoTitleMayReplace(current, "First message preview") {
			t.Fatalf("expected %q to be replaceable", current)
		}
	}
	if autoTitleMayReplace("Title manually changed by user", "First message preview") {
		t.Fatal("manual title must not be overwritten")
	}
}

func TestAutoTitleIsUsable(t *testing.T) {
	for _, generated := range []string{"", "new conversation"} {
		if autoTitleIsUsable(generated) {
			t.Fatalf("placeholder title %q must be rejected", generated)
		}
	}
	if !autoTitleIsUsable("Organize project settings") {
		t.Fatal("generated title should be accepted")
	}
}
