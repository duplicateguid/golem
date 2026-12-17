package descriptor

import (
	"reflect"
	"strings"
	"testing"
)

const (
	clusterName = "cluster"
	clusterPath = "projects/golem-cluster"

	header = "apiVersion: golem.udit.ca/v1\nkind: PluginRepo\n"
)

// entry renders a one-plugin document with extra lines on the entry.
func entry(name, dir string, extra ...string) string {
	doc := header + "plugins:\n  - name: " + name + "\n    path: " + dir + "\n"
	for _, line := range extra {
		doc += "    " + line + "\n"
	}
	return doc
}

func TestParse(t *testing.T) {
	doc := entry(clusterName, clusterPath,
		`tagPattern: "plugins/{name}/{version}"`,
		"shortDescription: Manage local clusters",
		"version: 1.3.0",
		`golemVersion: ">=1.0.0 <2.0.0"`,
		"platforms: [linux/amd64]")

	got, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	want := &Repo{APIVersion: apiVersion, Kind: kind, Plugins: []Plugin{{
		Name:             clusterName,
		Path:             clusterPath,
		TagPattern:       "plugins/{name}/{version}",
		ShortDescription: "Manage local clusters",
		Version:          "1.3.0",
		GolemVersion:     ">=1.0.0 <2.0.0",
		Platforms:        []string{"linux/amd64"},
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse() = %+v, want %+v", got, want)
	}
}

func TestParseAccepts(t *testing.T) {
	cases := map[string]string{
		"no plugins":             header + "plugins: []\n",
		"plugin at the root":     entry(clusterName, "."),
		"dotted name":            entry("my.tool", "tools/my.tool"),
		"pattern without a name": entry(clusterName, clusterPath, `tagPattern: "{name}-{version}"`),
		"version only pattern":   entry(clusterName, clusterPath, `tagPattern: "release/{version}"`),
		"monorepo pattern":       entry(clusterName, clusterPath, `tagPattern: "projects/golem-{name}/v{version}"`),
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(doc)); err != nil {
				t.Errorf("Parse() error = %v", err)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	cases := map[string]struct{ doc, want string }{
		"empty":            {"", "the file is empty"},
		"not yaml":         {"plugins: [", "parsing golem-plugins.yaml"},
		"unknown top key":  {header + "extra: 1\n", "field extra not found"},
		"unknown key":      {entry(clusterName, clusterPath, "tag: x"), "field tag not found"},
		"second document":  {header + "---\n" + header, "more than one YAML document"},
		"apiVersion":       {"apiVersion: golem.udit.ca/v2\nkind: PluginRepo\n", "unsupported apiVersion"},
		"no apiVersion":    {"kind: PluginRepo\n", "unsupported apiVersion"},
		"kind":             {"apiVersion: golem.udit.ca/v1\nkind: PluginIndex\n", "unsupported kind"},
		"no name":          {entry(`""`, clusterPath), "not a valid plugin name"},
		"name escapes":     {entry("../x", clusterPath), "not a valid plugin name"},
		"name with dot":    {entry("tools.", clusterPath), "not a valid plugin name"},
		"no path":          {header + "plugins:\n  - name: cluster\n", "must be a clean"},
		"absolute path":    {entry(clusterName, "/etc"), "must be a clean"},
		"path escapes":     {entry(clusterName, "../x"), "must be a clean"},
		"unclean path":     {entry(clusterName, "a//b"), "must be a clean"},
		"trailing slash":   {entry(clusterName, "a/"), "must be a clean"},
		"backslash path":   {entry(clusterName, `'a\b'`), "must be a clean"},
		"no version slot":  {entry(clusterName, clusterPath, `tagPattern: "{name}"`), "exactly once"},
		"two versions":     {entry(clusterName, clusterPath, `tagPattern: "{version}-{version}"`), "exactly once"},
		"other slot":       {entry(clusterName, clusterPath, `tagPattern: "{os}/{version}"`), "only use the placeholders"},
		"stray brace":      {entry(clusterName, clusterPath, `tagPattern: "}{version}"`), "only use the placeholders"},
		"space in pattern": {entry(clusterName, clusterPath, `tagPattern: "a {version}"`), "spaces or control"},
		"listed twice": {
			entry(clusterName, clusterPath) + "  - name: cluster\n    path: other\n", "listed twice"},
		"traversal and query": {
			entry(clusterName, clusterPath, `tagPattern: "../../x?y=[{version}"`), "must not contain"},
		"dot dot":            {entry(clusterName, clusterPath, `tagPattern: "a/../{version}"`), `contain ".."`},
		"question mark":      {entry(clusterName, clusterPath, `tagPattern: "v?{version}"`), `contain "?"`},
		"asterisk":           {entry(clusterName, clusterPath, `tagPattern: "v*{version}"`), `contain "*"`},
		"open bracket":       {entry(clusterName, clusterPath, `tagPattern: "[{version}"`), `contain "["`},
		"backslash":          {entry(clusterName, clusterPath, `tagPattern: 'v\{version}'`), `contain "\\"`},
		"tilde":              {entry(clusterName, clusterPath, `tagPattern: "v~{version}"`), `contain "~"`},
		"caret":              {entry(clusterName, clusterPath, `tagPattern: "v^{version}"`), `contain "^"`},
		"colon":              {entry(clusterName, clusterPath, `tagPattern: "v:{version}"`), `contain ":"`},
		"fragment":           {entry(clusterName, clusterPath, `tagPattern: "v#{version}"`), `contain "#"`},
		"percent encoding":   {entry(clusterName, clusterPath, `tagPattern: "%2e%2e/{version}"`), `contain "%"`},
		"reflog syntax":      {entry(clusterName, clusterPath, `tagPattern: "v@{{version}"`), "only use the placeholders"},
		"double slash":       {entry(clusterName, clusterPath, `tagPattern: "a//{version}"`), `contain "//"`},
		"leading slash":      {entry(clusterName, clusterPath, `tagPattern: "/v{version}"`), "must not start"},
		"leading dash":       {entry(clusterName, clusterPath, `tagPattern: "-v{version}"`), "must not start"},
		"trailing slash tag": {entry(clusterName, clusterPath, `tagPattern: "v{version}/"`), "must not end"},
		"trailing dot":       {entry(clusterName, clusterPath, `tagPattern: "v{version}."`), "must not end"},
		"trailing lock":      {entry(clusterName, clusterPath, `tagPattern: "v{version}.lock"`), "component"},
		"locked component":   {entry(clusterName, clusterPath, `tagPattern: "a.lock/{version}"`), "component"},
		"hidden component":   {entry(clusterName, clusterPath, `tagPattern: "a/.b/{version}"`), "component"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Parse([]byte(tc.doc))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Parse() = %+v, %v; want an error containing %q", got, err, tc.want)
			}
		})
	}
}

func TestParseRemoteIgnoresUnknownKeys(t *testing.T) {
	doc := entry(clusterName, clusterPath, "future: true") + "extra: 1\n"

	got, err := ParseRemote([]byte(doc))
	if err != nil {
		t.Fatalf("ParseRemote() error = %v", err)
	}
	want := &Repo{APIVersion: apiVersion, Kind: kind, Plugins: []Plugin{{Name: clusterName, Path: clusterPath}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseRemote() = %+v, want %+v", got, want)
	}
	if _, err := Parse([]byte(doc)); err == nil {
		t.Error("Parse() accepted unknown keys")
	}
}

func TestParseRemoteRejects(t *testing.T) {
	const newer = "apiVersion: golem.udit.ca/v2\nkind: PluginRepo\n"
	cases := map[string]struct{ doc, want string }{
		"empty":              {"", "the file is empty"},
		"not yaml":           {"plugins: [", "parsing golem-plugins.yaml"},
		"newer apiVersion":   {newer, `unsupported apiVersion "golem.udit.ca/v2"`},
		"newer shape":        {newer + "plugins: {cluster: {}}\n", `unsupported apiVersion "golem.udit.ca/v2"`},
		"no apiVersion":      {"kind: PluginRepo\n", "unsupported apiVersion"},
		"kind":               {"apiVersion: golem.udit.ca/v1\nkind: PluginIndex\n", "unsupported kind"},
		"second document":    {header + "---\n" + header, "more than one YAML document"},
		"name escapes":       {entry("../x", clusterPath), "not a valid plugin name"},
		"absolute path":      {entry(clusterName, "/etc"), "must be a clean"},
		"tag pattern":        {entry(clusterName, clusterPath, `tagPattern: "../{version}"`), "must not contain"},
		"listed twice":       {entry(clusterName, clusterPath) + "  - name: cluster\n    path: other\n", "listed twice"},
		"wrong type of list": {header + "plugins: {}\n", "cannot unmarshal"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := ParseRemote([]byte(tc.doc))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ParseRemote() = %+v, %v; want an error containing %q", got, err, tc.want)
			}
		})
	}
}

func TestFind(t *testing.T) {
	repo := &Repo{Plugins: []Plugin{{Name: "tools"}, {Name: clusterName}}}

	found, ok := repo.Find(clusterName)
	if !ok || found != &repo.Plugins[1] {
		t.Errorf("Find(%q) = %v, %v; want the entry in the repo", clusterName, found, ok)
	}
	if missing, ok := repo.Find("report"); ok || missing != nil {
		t.Errorf("Find(report) = %v, %v; want nothing", missing, ok)
	}
}

func TestMarshal(t *testing.T) {
	repo := &Repo{Plugins: []Plugin{{
		Name:         clusterName,
		Path:         clusterPath,
		TagPattern:   "{name}-{version}",
		Version:      "1.0.0",
		GolemVersion: ">=1.0.0 <2.0.0",
		Platforms:    []string{"linux/amd64"},
	}}}

	data, err := Marshal(repo)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if repo.APIVersion != "" || repo.Kind != "" {
		t.Errorf("Marshal() changed its argument: %+v", repo)
	}
	got, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse(Marshal()) error = %v\n%s", err, data)
	}
	want := &Repo{APIVersion: apiVersion, Kind: kind, Plugins: repo.Plugins}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
	if !strings.HasPrefix(string(data), header+"plugins:\n  - name: cluster\n    path: ") {
		t.Errorf("unexpected layout:\n%s", data)
	}
}

func TestMarshalRejects(t *testing.T) {
	cases := map[string]*Repo{
		"invalid plugin":   {Plugins: []Plugin{{Name: clusterName}}},
		"other apiVersion": {APIVersion: "v0"},
	}
	for name, repo := range cases {
		t.Run(name, func(t *testing.T) {
			if data, err := Marshal(repo); err == nil {
				t.Errorf("Marshal() = %s, want an error", data)
			}
		})
	}
}
