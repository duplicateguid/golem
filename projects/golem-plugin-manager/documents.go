package main

// The --json documents of `gol plugin …`, which with the exit codes are all
// the plugin manager knows of the core. Every status, health and error code is
// a plain string: one this build does not know is shown as its text.

const (
	statusInvalid = "invalid"
	statusMissing = "missing" // a required plugin that is not installed

	healthBroken       = "broken"
	healthInert        = "inert"
	healthIncompatible = "incompatible"
	healthReserved     = "reserved-name" // a reserved name held by a repo that is not built in
	healthUnoffered    = "unoffered"     // no repo offers the plugin any more

	lockUnlocked  = "unlocked"
	lockSatisfied = "satisfied"
	lockMissing   = "missing"
	lockMismatch  = "mismatch"

	compatCompatible = "compatible"
	compatNot        = "incompatible"

	cacheError = "error"
	cacheNone  = "none" // a repo that was never fetched

	sourceRelease = "release"
	sourceLocal   = "local"
)

// Available is the newest release the cache knows of an installed plugin.
type Available struct {
	Version    string `json:"version"`
	ReleaseTag string `json:"releaseTag"`
	FetchedAt  string `json:"fetchedAt"`
	Stale      bool   `json:"stale"`
}

// Compatibility is a plugin against the running gol.
type Compatibility struct {
	Status       string `json:"status"`
	GolemVersion string `json:"golemVersion"`
	Running      string `json:"running"`
}

// Lock is a plugin against the workspace's lock file.
type Lock struct {
	Status    string `json:"status"`
	Workspace string `json:"workspace"`
	Version   string `json:"version"`
}

// Facts are the keys of a list entry beyond what a manifest says.
type Facts struct {
	Status            string        `json:"status"`
	Problem           string        `json:"problem"`
	Repo              string        `json:"repo"`
	Builtin           bool          `json:"builtin"`
	Required          bool          `json:"required"`
	RequiredBy        string        `json:"requiredBy"`
	RequiredRange     string        `json:"requiredRange"`
	Health            string        `json:"health"`
	HealthDetail      string        `json:"healthDetail"`
	Prebuilt          bool          `json:"prebuilt"`
	ActiveVersion     string        `json:"activeVersion"`
	PreviousVersion   string        `json:"previousVersion"`
	InstalledVersions []string      `json:"installedVersions"`
	Available         *Available    `json:"available"`
	Compatibility     Compatibility `json:"compatibility"`
	Lock              Lock          `json:"lock"`
	Describe          string        `json:"describe"`
	// Described is true when the plugin described itself; one that opted in
	// and did not works from its manifest alone.
	Described bool `json:"described"`
}

// DocError is the error of a --json document or of one of its results.
type DocError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// SearchCache says how current the data behind a search is.
type SearchCache struct {
	OldestFetchedAt string   `json:"oldestFetchedAt"`
	Stale           bool     `json:"stale"`
	FailedRepos     []string `json:"failedRepos"`
}

// SearchResult is one plugin as one repo offers it.
type SearchResult struct {
	Name              string   `json:"name"`
	Repo              string   `json:"repo"`
	Layer             string   `json:"layer"`
	Builtin           bool     `json:"builtin"`
	Described         bool     `json:"described"`
	ShortDescription  string   `json:"shortDescription"`
	LatestVersion     string   `json:"latestVersion"`
	ReleaseTag        string   `json:"releaseTag"`
	Platforms         []string `json:"platforms"`
	PlatformSupported bool     `json:"platformSupported"`
	GolemVersion      string   `json:"golemVersion"`
	Compatibility     string   `json:"compatibility"`
	Installed         bool     `json:"installed"`
	InstalledVersion  string   `json:"installedVersion"`
	UpdateAvailable   bool     `json:"updateAvailable"`
	ShadowedBy        string   `json:"shadowedBy"`
}

// SearchDoc is `gol plugin search --json`.
type SearchDoc struct {
	Schema  int            `json:"schema"`
	Query   string         `json:"query"`
	Cache   SearchCache    `json:"cache"`
	Results []SearchResult `json:"results"`
}

// RepoCache is the state of one repo's cached data.
type RepoCache struct {
	Status    string `json:"status"`
	FetchedAt string `json:"fetchedAt"`
	Stale     bool   `json:"stale"`
	Error     string `json:"error"`
}

// Repo is one repo of the index.
type Repo struct {
	Repo      string    `json:"repo"`
	Layer     string    `json:"layer"`
	Builtin   bool      `json:"builtin"`
	Removable bool      `json:"removable"`
	Track     string    `json:"track"`
	Hooks     string    `json:"hooks"`
	Plugins   []string  `json:"plugins"`
	Cache     RepoCache `json:"cache"`
}

// Layer is one layer of the index.
type Layer struct {
	Layer  string `json:"layer"`
	Path   string `json:"path"`
	Serial *int   `json:"serial"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

// RepoListDoc is `gol plugin repo list --json`.
type RepoListDoc struct {
	Schema int     `json:"schema"`
	Layers []Layer `json:"layers"`
	Repos  []Repo  `json:"repos"`
}

// Hooks are the commands a plugin runs when installed and updated.
type Hooks struct {
	Install string `json:"install"`
	Update  string `json:"update"`
}

// Command is one command a plugin adds.
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Default     bool   `json:"default"`
}

// VersionSource is where one installed version came from.
type VersionSource struct {
	Type       string `json:"type"`
	Repo       string `json:"repo"`
	ReleaseTag string `json:"releaseTag"`
	Platform   string `json:"platform"`
	AssetName  string `json:"assetName"`
	AssetURL   string `json:"assetUrl"`
	SHA256     string `json:"sha256"`
}

// Version is one installed version of a plugin.
type Version struct {
	Version     string        `json:"version"`
	Active      bool          `json:"active"`
	Previous    bool          `json:"previous"`
	Verified    bool          `json:"verified"`
	InstalledAt string        `json:"installedAt"`
	Source      VersionSource `json:"source"`
	LockedBy    []string      `json:"lockedBy"`
}

// InfoPlugin is the plugin of `gol plugin info --json`. For a plugin that is
// not installed only the cache facts are set.
type InfoPlugin struct {
	InstalledPlugin
	Author          string    `json:"author"`
	Homepage        string    `json:"homepage"`
	LongDescription string    `json:"longDescription"`
	Examples        []string  `json:"examples"`
	Platforms       []string  `json:"platforms"`
	Hooks           Hooks     `json:"hooks"`
	HooksSkipped    bool      `json:"hooksSkipped"`
	HookConsent     string    `json:"hookConsent"`
	Commands        []Command `json:"commands"`
	Versions        []Version `json:"versions"`
}

// InfoDoc is `gol plugin info <name> --json`.
type InfoDoc struct {
	Schema    int        `json:"schema"`
	Installed bool       `json:"installed"`
	Plugin    InfoPlugin `json:"plugin"`
}

// Consent is a hook that needs an answer before it runs.
type Consent struct {
	Repo       string            `json:"repo"`
	Plugin     string            `json:"plugin"`
	Version    string            `json:"version"`
	Reason     string            `json:"reason"`
	Hooks      Hooks             `json:"hooks"`
	Approved   map[string]string `json:"approved"`
	WorkingDir string            `json:"workingDir"`
	Retry      []string          `json:"retry"`
	// hashes are the SHA-256 of the hooks as gol wrote them (each line's
	// trailing spaces and tabs trimmed, spec §5.6), the only values a retry
	// may allow.
	hashes []string
}

// ActionResult is what a mutating command did to one plugin.
type ActionResult struct {
	Name    string    `json:"name"`
	Status  string    `json:"status"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	Repo    string    `json:"repo"`
	Message string    `json:"message"`
	Error   *DocError `json:"error"`
	Consent *Consent  `json:"consent"`
}

// ActionDoc is the document of a mutating command.
type ActionDoc struct {
	Schema  int            `json:"schema"`
	Action  string         `json:"action"`
	Results []ActionResult `json:"results"`
	Error   *DocError      `json:"error"`
}
