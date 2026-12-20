package index

import (
	"errors"
	"testing"
)

const (
	wsRepo    = "ws/extras"
	wsOtherIx = "ws/other"
)

// TestWorkspaceLayer: the repos a declaration names are one more layer, for
// that workspace only, below every other and never built in (§8.9).
func TestWorkspaceLayer(t *testing.T) {
	base := resolveFixture(t)
	offers := cached(map[string][]string{wsRepo: {"wsonly", "dup", reservedA, "solo"}})
	ws := base.WithWorkspaceRepos([]string{wsRepo, "acme/ALPHA"})

	t.Run("resolves a name only the workspace's repo offers", func(t *testing.T) {
		e, err := ws.Resolve("wsonly", ResolveOpts{Offers: offers})
		if err != nil || e.Repo != wsRepo || e.Layer != LayerWorkspace || e.Trusted {
			t.Fatalf("Resolve = %+v, %v; want the workspace's untrusted entry", e, err)
		}
	})
	t.Run("ranks below every other layer", func(t *testing.T) {
		// acme/alpha (user layer) and the workspace repo both offer solo.
		e, err := ws.Resolve("solo", ResolveOpts{Offers: offers})
		if err != nil || e.Repo != "acme/alpha" {
			t.Fatalf("Resolve = %+v, %v; want the user's repo to win", e, err)
		}
		if got, losers := ws.Shadowed("solo", offers); got != "acme/alpha" || len(losers) != 1 || losers[0] != wsRepo {
			t.Errorf("Shadowed = %q, %v", got, losers)
		}
	})
	t.Run("a repo another layer lists keeps that layer", func(t *testing.T) {
		if e, ok := ws.Repo("acme/alpha"); !ok || e.Layer != LayerUser {
			t.Errorf("entry = %+v, %v; want the user layer", e, ok)
		}
	})
	t.Run("cannot satisfy a reserved name", func(t *testing.T) {
		// The workspace repo offers a reserved name, no built-in repo does.
		ix := squatted(t, "repos:\n  - repo: "+squatter+"\n")
		w := ix.WithWorkspaceRepos([]string{wsRepo})
		_, err := w.Resolve(reservedA, ResolveOpts{Offers: cached(map[string][]string{wsRepo: {reservedA}})})
		if err == nil || (!errors.Is(err, ErrReservedName) && w.Trusted(wsRepo)) {
			t.Fatalf("Resolve = %v; want the reserved name refused", err)
		}
		if e, err := w.Resolve(reservedA, ResolveOpts{Offers: cached(map[string][]string{wsRepo: {reservedA}})}); err == nil && e.Repo == wsRepo {
			t.Errorf("a workspace repo satisfied the reserved name %q", reservedA)
		}
	})
	t.Run("never built in", func(t *testing.T) {
		if ws.Trusted(wsRepo) {
			t.Error("the workspace's repo is trusted")
		}
	})
	t.Run("does not leak into the index it came from", func(t *testing.T) {
		if _, ok := base.Repo(wsRepo); ok {
			t.Error("the original index lists the workspace's repo")
		}
		if _, err := base.Resolve("wsonly", ResolveOpts{Offers: offers}); err == nil {
			t.Error("another workspace's index resolves a name only this workspace's repo offers")
		}
		other := base.WithWorkspaceRepos([]string{wsOtherIx})
		if _, ok := other.Repo(wsRepo); ok {
			t.Error("a second workspace sees the first one's repo")
		}
		if n := len(base.Repos()); n != len(other.Repos())-1 {
			t.Errorf("entries: base %d, other %d", n, len(other.Repos()))
		}
	})
}
