//go:build integration && linux

package integration

import (
	"strings"
	"testing"
)

// TestProfilesList drives 'gol deploy profiles list' against the profile
// fixture.
func TestProfilesList(t *testing.T) {
	dir := profileFixture(t).scaffold(t)
	writeProfileClusterConfig(t, dir)

	out, exitCode := runGolemWithStubs(t, dir, nil, deployCmd, "profiles", "list")
	if exitCode != 0 {
		t.Fatalf("gol deploy profiles list exited %d:\n%s", exitCode, out)
	}
	for _, want := range []string{
		`Override profiles for cluster "` + profileClusterName + `"`,
		"default",
		"[always applied]",
		profileName,
		"(" + profileChartName + ")",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	out, exitCode = runGolemWithStubs(t, dir, nil, deployCmd, "profiles", "list", clusterFlag, "nope")
	if exitCode == 0 {
		t.Errorf("an undefined cluster should fail, got exit 0:\n%s", out)
	}
}
