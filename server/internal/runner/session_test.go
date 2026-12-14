package runner

import "testing"

func TestPathsForRejectsNonCanonicalIDs(t *testing.T) {
	for _, id := range []string{"", "../x", "K3X9Q2M7TZ1A", "k3x9q2m7tz1", "6f1c7a52-6a55-4d8e-9a39-1ea1d7d6f4b8"} {
		if _, err := pathsFor(id); err == nil {
			t.Errorf("pathsFor(%q) succeeded", id)
		}
	}
	p, err := pathsFor("k3x9q2m7tz1a")
	if err != nil || p.Workspace != "/workspace" || p.home() != "/var/lib/mobius-session/home" {
		t.Fatalf("pathsFor() = %+v, %v", p, err)
	}
}
