package knock

import "testing"

// The device chooses the host account that it can use. The control service
// accepts any non-root account name and never approves a single device, so a
// device without the host installer can still report its built-in account.
func TestReportedHostAccountNeedsNoDeviceApproval(t *testing.T) {
	for _, name := range []string{"ictrek", "vivibit", "vos_support", "support"} {
		if !validReportedUsers(name, nil) {
			t.Fatalf("host account %q must be accepted", name)
		}
	}
	if validReportedUsers("root", nil) {
		t.Fatal("the root account must be rejected")
	}
	if validReportedUsers("not a name", nil) {
		t.Fatal("an invalid account name must be rejected")
	}
	if validReportedUsers("vos_support", []string{"ictrek"}) {
		t.Fatal("the managed account list must only name vos_support")
	}
}
