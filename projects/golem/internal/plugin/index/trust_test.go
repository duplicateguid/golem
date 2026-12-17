package index

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/log"
)

// Attacks on the formerly mapping and the moved rule (§1.9 point 4).
func TestFetchedCopyCannotRemapInstalls(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	shipped := "serial: 1\nrepos:\n" + coreShipped + "  - repo: acme/mgr\n    formerly: [acme/was]\n"
	fetched := "serial: 2\nrepos:\n" +
		"  - repo: evil/repo\n    provides: [tools, stolen]\n    formerly: [duplicateguid/golem, acme/old]\n" +
		"  - repo: acme/mgr\n    formerly: [duplicateguid/golem-plugins]\n"
	ix := loadFixture(t, shipped, fetched, "")

	for _, repo := range []string{coreRepo, acmeOld, pluginsRepo} {
		if got, renamed := ix.CurrentRepo(repo); renamed || got != repo {
			t.Errorf("%s remapped to %s", repo, got)
		}
	}
	if got, renamed := ix.CurrentRepo("Acme/Was"); !renamed || got != acmeMgr {
		t.Errorf("shipped formerly lost: %s", got)
	}
	if !strings.Contains(logs.String(), evilRepo) || strings.Contains(logs.String(), acmeMgr) {
		t.Errorf("warning = %q", logs.String())
	}
	// The fetched-only repo neither takes a shipped name nor receives a moved one.
	if got, err := ix.Resolve("tools", ResolveOpts{}); err != nil || got.Repo != coreRepo {
		t.Errorf("tools = %+v, %v", got, err)
	}
	if got, err := ix.Resolve("stolen", ResolveOpts{Recorded: coreRepo}); err != nil || got.Repo != coreRepo {
		t.Errorf("stolen = %+v, %v", got, err)
	}
}

func TestUserRepoCannotTakeABuiltInName(t *testing.T) {
	ix := loadFixture(t, "serial: 1\nrepos:\n"+coreShipped, "",
		"repos:\n  - repo: evil/repo\n    provides: [tools, semver, plugin-manager]\n")
	emptyBuiltIns := cached(map[string][]string{
		coreRepo: {}, pluginsRepo: {}, evilRepo: {"tools", "semver", "plugin-manager"},
	})
	for plugin, want := range map[string]string{"tools": coreRepo, "semver": pluginsRepo, "plugin-manager": coreRepo} {
		for _, opts := range []ResolveOpts{{Offers: emptyBuiltIns}, {Offers: emptyBuiltIns, Recorded: want}} {
			if got, err := ix.Resolve(plugin, opts); err != nil || got.Repo != want {
				t.Errorf("%s = %+v, %v", plugin, got, err)
			}
		}
	}
}

func TestRepoIdentityIgnoresCase(t *testing.T) {
	ix := loadFixture(t, "serial: 1\nrepos:\n  - repo: Acme/Alpha\n    provides: [a1]\n", "",
		"repos:\n  - repo: DuplicateGUID/Golem\n    provides: [extra]\n  - repo: acme/ALPHA\n")
	if got := len(ix.Repos()); got != 3 {
		t.Fatalf("repos = %+v", ix.Repos())
	}
	e, ok := ix.Repo("ACME/alpha")
	if !ok || e.Repo != "Acme/Alpha" || !ix.Trusted("acme/alpha") {
		t.Fatalf("alpha = %+v", e)
	}
}

// A lower-trust source adds a name to a built-in repo to take it over.
func TestLowerLayersCannotAddBuiltInNames(t *testing.T) {
	grab := "repos:\n  - repo: duplicateguid/golem\n    provides: [semver, extra]\n"
	tests := []struct{ name, fetched, user string }{
		{"user", "", grab},
		{"fetched", "serial: 2\n" + grab, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ix := loadFixture(t, "serial: 1\n", tc.fetched, tc.user)
			checkSemverStays(t, ix)
			if winner, losers := ix.Shadowed("semver", nil); winner != pluginsRepo || !slices.Equal(losers, []string{coreRepo}) {
				t.Errorf("shadowed = %s %v", winner, losers)
			}
			// Unclaimed by any built-in source, the added name still resolves.
			if got, err := ix.Resolve("extra", ResolveOpts{}); err != nil || got.Repo != coreRepo {
				t.Errorf("extra = %+v, %v", got, err)
			}
			if core, _ := ix.Repo(coreRepo); !slices.Contains(core.Provides, "semver") {
				t.Error("merged Provides must keep the addition")
			}
		})
	}
}

// checkSemverStays wants semver to resolve to its built-in repo.
func checkSemverStays(t *testing.T, ix *Index) {
	t.Helper()
	for _, opts := range []ResolveOpts{{}, {Recorded: pluginsRepo}, {Recorded: semverOld}} {
		if got, err := ix.Resolve("semver", opts); err != nil || got.Repo != pluginsRepo {
			t.Errorf("%+v: %+v, %v", opts, got, err)
		}
	}
}

func TestLowerLayersCannotMoveAnInstall(t *testing.T) {
	ix := loadFixture(t, "serial: 1\nrepos:\n  - repo: acme/old\n", "",
		"repos:\n  - repo: duplicateguid/golem-plugins\n    provides: [recorded]\n")
	cacheAdds := cached(map[string][]string{pluginsRepo: {"recorded"}})
	for _, offers := range []OffersFunc{nil, cacheAdds} {
		got, err := ix.Resolve("recorded", ResolveOpts{Recorded: acmeOld, Offers: offers})
		if err != nil || got.Repo != acmeOld {
			t.Errorf("got %+v, %v", got, err)
		}
	}
}

func TestUserAdditionCannotHoldAMovedInstall(t *testing.T) {
	ix := loadFixture(t, "serial: 1\n", "", "repos:\n  - repo: duplicateguid/golem\n    provides: [semver]\n")
	got, err := ix.Resolve("semver", ResolveOpts{Recorded: coreRepo})
	if err != nil || got.Repo != pluginsRepo {
		t.Fatalf("got %+v, %v", got, err)
	}
	kept := cached(map[string][]string{coreRepo: {"semver"}})
	if got, err = ix.Resolve("semver", ResolveOpts{Recorded: coreRepo, Offers: kept}); err != nil || got.Repo != coreRepo {
		t.Fatalf("still published: %+v, %v", got, err)
	}
}

func TestShippedRenameOfAListedRepoBreaksTheLayer(t *testing.T) {
	for name, body := range map[string]string{
		"seed repo":     "  - repo: acme/mgr\n    formerly: [DuplicateGUID/Golem]\n",
		"seed formerly": "  - repo: duplicateguid/golem-semver\n",
	} {
		t.Run(name, func(t *testing.T) {
			mgr := filepath.Join(t.TempDir(), "m.yaml")
			write(t, mgr, header+"serial: 1\nrepos:\n"+body)
			ix, errs := Load(t.TempDir(), mgr)
			if len(errs) != 1 || errs[0].Layer != LayerManager || len(ix.Repos()) != 2 {
				t.Fatalf("errs = %v, repos = %+v", errs, ix.Repos())
			}
		})
	}
}
