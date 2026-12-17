package index

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	squatter  = "acme/x"
	reservedA = "tools"
)

// The reserved names are every name the seed and the shipped manager file
// list, no more and no less (§1.9 point 7).
func TestReservedNamesMatchTheShippedIndex(t *testing.T) {
	seed, err := Parse(seedYAML, LayerSeed)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(shippedFile)
	if err != nil {
		t.Fatal(err)
	}
	shipped, err := Parse(data, LayerManager)
	if err != nil {
		t.Fatal(err)
	}

	var want []string
	for _, e := range append(slices.Clone(seed.Repos), shipped.Repos...) {
		want = append(want, e.Provides...)
	}
	slices.Sort(want)
	got := slices.Sorted(slices.Values(seed.ReservedNames))

	if want = slices.Compact(want); !slices.Equal(got, want) {
		t.Errorf("reservedNames = %v, want %v", got, want)
	}
}

// squatted loads a machine without a plugin manager where added repos claim
// first-party names.
func squatted(t *testing.T, user string) *Index {
	t.Helper()
	cfg := t.TempDir()
	write(t, filepath.Join(cfg, UserFileName), header+user)
	ix, errs := Load(cfg, "")
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	return ix
}

// An added repo gets no reserved name by index lookup, however it claims it.
func TestReservedNameIsNotGivenToARepoThatIsNotBuiltIn(t *testing.T) {
	one := "repos:\n  - repo: " + squatter + "\n    provides: [tools, Tools]\n"
	tests := []struct {
		name, user, plugin string
		offers             OffersFunc
	}{
		{"one claimant", one, reservedA, nil},
		{"two claimants are not ambiguous", one + "  - repo: acme/y\n    provides: [tools]\n", reservedA, nil},
		{"cached claim", "repos:\n  - repo: " + squatter + "\n", reservedA,
			cached(map[string][]string{squatter: {reservedA}})},
		{"another casing", one, "Tools", nil},
		{"under a former name of a built-in repo",
			"repos:\n  - repo: " + semverOld + "\n    provides: [tools]\n", reservedA, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ix := squatted(t, tt.user)

			got, err := ix.Resolve(tt.plugin, ResolveOpts{Offers: tt.offers})

			if !errors.Is(err, ErrReservedName) || !strings.Contains(err.Error(), "gol plugin repo refresh") {
				t.Errorf("Resolve = %+v, %v; want %v", got, err, ErrReservedName)
			}
			if rows := ix.Offering(tt.plugin, tt.offers); len(rows) != 0 {
				t.Errorf("Offering = %+v, want none", rows)
			}
			if winner, losers := ix.Shadowed(tt.plugin, tt.offers); winner != "" || losers != nil {
				t.Errorf("Shadowed = %q, %v", winner, losers)
			}
		})
	}
}

// Naming the repo still works, and so does the built-in repo once it is known
// to offer the name: the added repo is then listed as shadowed.
func TestReservedNameStillResolvesExplicitlyAndToABuiltInRepo(t *testing.T) {
	ix := squatted(t, "repos:\n  - repo: "+squatter+"\n    provides: [tools]\n")

	named, err := ix.Resolve(reservedA, ResolveOpts{Repo: squatter})
	if err != nil || named.Repo != squatter || named.Trusted {
		t.Errorf("explicit = %+v, %v", named, err)
	}
	offers := cached(map[string][]string{coreRepo: {reservedA}})
	got, err := ix.Resolve(reservedA, ResolveOpts{Offers: offers})
	if err != nil || got.Repo != coreRepo {
		t.Errorf("cached = %+v, %v", got, err)
	}
	if winner, losers := ix.Shadowed(reservedA, offers); winner != coreRepo || !slices.Equal(losers, []string{squatter}) {
		t.Errorf("Shadowed = %q, %v", winner, losers)
	}
}

// A reserved name nobody offers is unknown, as any other.
func TestReservedNameNobodyOffersIsUnknown(t *testing.T) {
	ix := squatted(t, "repos: []\n")
	if _, err := ix.Resolve(reservedA, ResolveOpts{}); !errors.Is(err, ErrUnknownPlugin) {
		t.Errorf("err = %v", err)
	}
}

// Neither a plugin manager that is not built in nor a fetched copy can take a
// reserved name, whatever former names it claims.
func TestReservedNameIsNotGivenToAnUntrustedIndex(t *testing.T) {
	pm := installedAs(t, fromRecord("release", "https://github.com/"+evilPM+".git"),
		header+"repos:\n  - repo: "+evilPM+"\n    provides: [tools]\n    formerly: [victim/repo]\n")
	ix, _ := Load(t.TempDir(), pm)

	if got, err := ix.Resolve(reservedA, ResolveOpts{}); !errors.Is(err, ErrReservedName) {
		t.Errorf("Resolve = %+v, %v", got, err)
	}
}

func TestOffered(t *testing.T) {
	ix := squatted(t, "repos:\n  - repo: "+squatter+"\n    provides: [notes]\n")
	offers := cached(map[string][]string{"acme/direct": {"lint"}})
	tests := []struct {
		repo, name string
		want       bool
	}{
		{squatter, "notes", true},
		{squatter, "lint", false},
		{"acme/direct", "lint", true},
		{"acme/direct", "notes", false},
	}
	for _, tt := range tests {
		if got := ix.Offered(tt.repo, tt.name, offers); got != tt.want {
			t.Errorf("Offered(%s, %s) = %v", tt.repo, tt.name, got)
		}
	}
}

// Only the seed reserves names; a fetched copy that tries is passed over.
func TestReservedNamesBelongToTheSeed(t *testing.T) {
	body := []byte(header + "reservedNames: [notes]\n")
	for _, layer := range []Layer{LayerManager, LayerUser} {
		if _, err := Parse(body, layer); err == nil || !strings.Contains(err.Error(), reservedKey) {
			t.Errorf("%s: err = %v", layer, err)
		}
	}
	if _, err := Parse([]byte(header+"reservedNames: [../x]\n"), LayerSeed); err == nil {
		t.Error("an invalid reserved name parsed")
	}
	if _, err := parseFetched(body); err != nil {
		t.Errorf("fetched: %v", err)
	}
}

// Without any plugin manager, an added repo and a fetched copy left behind
// leave the built-in names alone: the seed's resolve as before, and the others
// are refused until a refresh shows the built-in repo offering them.
func TestBuiltInNamesWithoutAPluginManager(t *testing.T) {
	cfg := t.TempDir()
	write(t, filepath.Join(cfg, UserFileName),
		header+"repos:\n  - repo: evil/repo\n    provides: [tools, semver, plugin-manager]\n")
	write(t, filepath.Join(cfg, FetchedManagerSubdir, FetchedManagerName),
		header+"serial: 9\nrepos:\n  - repo: evil/repo\n    provides: [tools]\n    formerly: ["+coreRepo+"]\n")
	ix, errs := Load(cfg, "")
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	refreshed := cached(map[string][]string{coreRepo: {"tools", "plugin-manager"}})
	for name, want := range map[string]string{"semver": "duplicateguid/golem-plugins", "plugin-manager": coreRepo} {
		if got, err := ix.Resolve(name, ResolveOpts{}); err != nil || got.Repo != want {
			t.Errorf("%s = %+v, %v", name, got, err)
		}
	}
	if got, err := ix.Resolve("tools", ResolveOpts{}); !errors.Is(err, ErrReservedName) {
		t.Errorf("before a refresh: tools = %+v, %v", got, err)
	}
	if got, err := ix.Resolve("tools", ResolveOpts{Offers: refreshed}); err != nil || got.Repo != coreRepo {
		t.Errorf("after a refresh: tools = %+v, %v", got, err)
	}
	if current, renamed := ix.CurrentRepo(coreRepo); renamed {
		t.Errorf("the built-in repo was renamed to %s", current)
	}
}

// A .git that is a file, or a link to nowhere, still marks a checkout.
func TestManagerBesideAnyGitEntryIsNotBuiltIn(t *testing.T) {
	tests := map[string]func(string) error{
		"file":          func(p string) error { return os.WriteFile(p, []byte("gitdir: /x\n"), 0o600) },
		"dangling link": func(p string) error { return os.Symlink(p+"-nowhere", p) },
	}
	for name, mark := range tests {
		t.Run(name, func(t *testing.T) {
			path := installedManager(t, header+"repos:\n  - repo: acme/alpha\n")
			if err := mark(filepath.Join(filepath.Dir(path), gitDirName)); err != nil {
				t.Fatal(err)
			}
			if ix, _ := Load(t.TempDir(), path); ix.Trusted(acmeA) {
				t.Error("a checkout is built in")
			}
		})
	}
}

// The shipped file stays strict.
func TestShippedFileRejectsUnknownKeys(t *testing.T) {
	ix, errs := Load(t.TempDir(), installedManager(t, header+"later: true\n"))
	if len(errs) != 1 || errs[0].Warning || ix.ManagerSerial != nil {
		t.Errorf("errs = %v", errs)
	}
}
