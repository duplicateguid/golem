package install

import "testing"

func TestDirectories(t *testing.T) {
	cases := []struct {
		name      string
		vars      map[string]string
		wantState string
		wantErr   bool
	}{
		{name: "XDG dirs", vars: map[string]string{"XDG_STATE_HOME": "/x/state", "HOME": "/h"}, wantState: "/x/state/golem"},
		{name: "relative XDG dirs are ignored per the spec", vars: map[string]string{"XDG_STATE_HOME": "rel", "HOME": "/h"},
			wantState: "/h/.local/state/golem"},
		{name: "no home", vars: map[string]string{}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, err := StateDir(installTestEnv(tc.vars, nil))
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v; want error %v", err, tc.wantErr)
			}
			if state != tc.wantState {
				t.Fatalf("state dir %q; want %q", state, tc.wantState)
			}
		})
	}
	if LockFile("/s") != "/s/tools.lock" || LogDir("/s") != "/s/tools-logs" {
		t.Errorf("lock %q, logs %q", LockFile("/s"), LogDir("/s"))
	}
}
