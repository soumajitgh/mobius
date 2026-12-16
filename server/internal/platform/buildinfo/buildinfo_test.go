package buildinfo

import "testing"

func TestVersionPrefersStampedVersion(t *testing.T) {
	previous := version
	t.Cleanup(func() { version = previous })

	version = "0.1.0+beta.1"
	if got := Version(); got != "0.1.0+beta.1" {
		t.Fatalf("Version() = %q, want the stamped version", got)
	}
}

func TestVersionFallsBackWithoutStamp(t *testing.T) {
	previous := version
	t.Cleanup(func() { version = previous })

	version = ""
	if got := Version(); got == "" {
		t.Fatal("Version() is empty without a stamped version")
	}
}
