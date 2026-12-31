package generators

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strconv"
	"strings"
)

// This file implements the `golem:generated` section-marker model described in
// the "Convention-Based Workspace Generation" ADR
// (docs/content/docs/contributing/adrs/convention-based-workspace-generation.md).
//
// A managed section is a contiguous block of a generated file delimited by a
// begin marker and a matching end marker:
//
//	# golem:generated <name> <version> [sha256:<digest>[@<cli-version>]]
//	...content owned by golem...
//	# golem:generated-end <name>
//
// The optional stamp records the body golem wrote (see ContentHash) and the CLI
// version that first wrote it. A body that still matches its stamped hash was
// never edited, so a NEWER `gol update workspace` may replace it with its
// template outright. Parsers of older golem versions ignore the extra
// field.
//
// The comment syntax that wraps the marker keyword varies per file type (see
// MarkerStyle). Content between the markers is golem-managed; everything else
// is user-owned. This model underpins drift detection, verbatim section
// replacement (update), and eject/migration.
//
// It coexists with the file-level `# golem:keep` marker (see generator.go):
// a `golem:keep` line, or a file-level `golem:generated` stamp with no
// matching end marker, is treated as ordinary (user-owned) content and never
// parsed as a managed section.

// Marker keywords. These are intentionally distinct tokens: because whitespace
// splitting yields exact tokens, "golem:generated-end" never collides with the
// "golem:generated" begin keyword.
const (
	sectionBeginKeyword = "golem:generated"
	sectionEndKeyword   = "golem:generated-end"
)

// MarkerStyle identifies the comment syntax used to wrap section markers for a
// given family of generated files.
type MarkerStyle int

const (
	// MarkerStyleHash wraps markers in a shell-style comment: `# <marker>`.
	// Used for YAML (workflows, taskfiles) and Dockerfiles.
	MarkerStyleHash MarkerStyle = iota
	// MarkerStyleHugo wraps markers in a Go/Hugo template comment:
	// `{{/* <marker> */}}`. Used for Hugo HTML layouts.
	MarkerStyleHugo
	// MarkerStyleHTML wraps markers in an HTML comment: `<!-- <marker> -->`.
	// Used for Markdown documents.
	MarkerStyleHTML
)

// String returns a short, stable identifier for the marker style.
func (s MarkerStyle) String() string {
	switch s {
	case MarkerStyleHash:
		return "hash"
	case MarkerStyleHugo:
		return "hugo"
	case MarkerStyleHTML:
		return "html"
	default:
		return "unknown"
	}
}

// markerDelims holds the opening and closing delimiters that surround a marker
// keyword for a MarkerStyle.
type markerDelims struct {
	open  string
	close string
}

// delims returns the comment delimiters for the marker style.
func (s MarkerStyle) delims() markerDelims {
	switch s {
	case MarkerStyleHash:
		return markerDelims{open: "# ", close: ""}
	case MarkerStyleHugo:
		return markerDelims{open: "{{/* ", close: " */}}"}
	case MarkerStyleHTML:
		return markerDelims{open: "<!-- ", close: " -->"}
	default:
		return markerDelims{open: "# ", close: ""}
	}
}

// beginMarker returns the canonical begin-marker line (no indentation, no
// trailing newline) for the given section name and version.
func (s MarkerStyle) beginMarker(name, version string) string {
	return s.stampedBeginMarker(name, version, "")
}

// stampedBeginMarker returns the canonical begin-marker line carrying the
// optional content hash. An empty hash yields the unstamped form.
func (s MarkerStyle) stampedBeginMarker(name, version, hash string) string {
	d := s.delims()
	marker := d.open + sectionBeginKeyword + " " + name + " " + version
	if hash != "" {
		marker += " " + hash
	}
	return marker + d.close
}

// endMarker returns the canonical end-marker line (no indentation, no trailing
// newline) for the given section name.
func (s MarkerStyle) endMarker(name string) string {
	d := s.delims()
	return d.open + sectionEndKeyword + " " + name + d.close
}

// MarkerStyleForFilename returns the MarkerStyle appropriate for a file, chosen
// from its name/extension. Unknown types default to MarkerStyleHash.
func MarkerStyleForFilename(name string) MarkerStyle {
	base := filepath.Base(name)
	if base == "Dockerfile" || strings.HasPrefix(base, "Dockerfile.") ||
		strings.HasSuffix(base, ".dockerfile") {
		return MarkerStyleHash
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".yaml", ".yml":
		return MarkerStyleHash
	case ".md", ".markdown":
		return MarkerStyleHTML
	case ".html", ".htm", ".gohtml", ".tmpl":
		return MarkerStyleHugo
	default:
		return MarkerStyleHash
	}
}

// ManagedSection is a single golem-managed block within a generated file. Name
// identifies the section (matched between begin and end markers), Version is the
// golem/template version stamped in the begin marker, and Content is the
// verbatim text between the marker lines (excluding the marker lines
// themselves). Hash is the optional content hash stamped in the begin marker
// (see ContentHash); it is empty for an unstamped marker.
type ManagedSection struct {
	Name    string
	Version string
	Content string
	Hash    string
}

// contentHashPrefix introduces the content-hash field of a begin marker.
const contentHashPrefix = "sha256:"

// contentHashLen is the number of hex digits of the SHA-256 digest a marker
// carries. Twelve digits (48 bits) are ample to tell an edited body from the one
// golem wrote; the stamp is a provenance record, not a security control.
const contentHashLen = 12

// ContentHash returns the content-hash stamp for a managed section body:
// "sha256:" followed by the first contentHashLen hex digits of the SHA-256 of
// the body with CRLF line endings normalised to LF, so a CRLF checkout of an
// unedited body still verifies.
func ContentHash(content string) string {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(content, "\r\n", "\n")))
	return contentHashPrefix + hex.EncodeToString(sum[:])[:contentHashLen]
}

// stampVersionSep separates a stamp's content hash from the CLI version that
// first wrote the body.
const stampVersionSep = "@"

// contentStamp returns the begin-marker stamp for a body golem writes:
// ContentHash(content), followed by "@<version>" when the CLI version is known.
// The version orders stamps, so a CLI only ever upgrades a body an older
// template wrote (see stampedBefore).
func contentStamp(content, version string) string {
	if version == "" || strings.ContainsAny(version, " \t\r\n"+stampVersionSep) {
		return ContentHash(content)
	}
	return ContentHash(content) + stampVersionSep + version
}

// stampHash returns the content-hash part of a stamp.
func stampHash(stamp string) string {
	h, _, _ := strings.Cut(stamp, stampVersionSep)
	return h
}

// stampVersion returns the CLI-version part of a stamp, or "" when it has none.
func stampVersion(stamp string) string {
	_, v, _ := strings.Cut(stamp, stampVersionSep)
	return v
}

// Unedited reports whether the section carries a content hash that still
// matches its body: golem wrote exactly this body and nobody has changed it
// since. A section without a hash is never reported unedited.
func (s ManagedSection) Unedited() bool {
	return s.Hash != "" && stampHash(s.Hash) == ContentHash(s.Content)
}

// Upgradable reports whether the section may be replaced with the reference
// template ref outright: its body is unedited, and the CLI that wrote it is
// strictly older than the one that rendered ref. Without the ordering, two CLI
// versions sharing a repository would each "upgrade" the other's body back to
// their own template forever; a body a newer CLI wrote is left to the ordinary
// additive reconciliation instead.
func (s ManagedSection) Upgradable(ref ManagedSection) bool {
	return s.Unedited() && stampedBefore(stampVersion(s.Hash), stampVersion(ref.Hash))
}

// WrittenByNewer reports whether the section is an unedited body a strictly
// NEWER CLI wrote than the one that rendered ref. Such a body belongs to that
// newer template: the running CLI must neither replace it nor repair it toward
// its own older template, or the newer CLI would later mistake the result for a
// user edit.
func (s ManagedSection) WrittenByNewer(ref ManagedSection) bool {
	return s.Unedited() && stampedBefore(stampVersion(ref.Hash), stampVersion(s.Hash))
}

// withRenderedStamp returns s carrying rendered — the stamp the merge render
// gives the same section — when s has no stamp of its own and rendered
// certifies s's body.
//
// The merge render is the authority on provenance: it creates a stamp only for
// a body golem is known to have generated (provenanceStamper). An unstamped body on disk
// that such a stamp certifies is therefore exactly that generated body, and
// drift and reconciliation judge it as stamped. A stamp already on disk always
// wins, and a render stamp that does not match the body is ignored.
func withRenderedStamp(s ManagedSection, rendered string) ManagedSection {
	if s.Hash == "" && rendered != "" && stampHash(rendered) == ContentHash(s.Content) {
		s.Hash = rendered
	}
	return s
}

// stampedBefore reports whether CLI version a is strictly older than b,
// comparing the numeric major.minor.patch core only. It is false whenever
// either version is not of that form (for example "dev"), and for two builds
// of the same core (prereleases included), so an unknown order never upgrades.
func stampedBefore(a, b string) bool {
	av, aok := versionCore(a)
	bv, bok := versionCore(b)
	if !aok || !bok {
		return false
	}
	for i := range av {
		if av[i] != bv[i] {
			return av[i] < bv[i]
		}
	}
	return false
}

// versionCore parses the major.minor.patch core of a version such as "5.1.0",
// "v5.1.0" or "5.1.0-alpha.3+abc".
func versionCore(v string) ([3]int, bool) {
	var core [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != len(core) {
		return core, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return core, false
		}
		core[i] = n
	}
	return core, true
}

// isContentHash reports whether field is a well-formed content-hash stamp,
// optionally followed by "@<version>".
func isContentHash(field string) bool {
	hash, version, hasVersion := strings.Cut(field, stampVersionSep)
	if hasVersion && version == "" {
		return false
	}
	digest, ok := strings.CutPrefix(hash, contentHashPrefix)
	if !ok || len(digest) != contentHashLen {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

// SectionBeginMarker returns the begin-marker line for a section in the given
// style, without indentation or a trailing newline.
func SectionBeginMarker(style MarkerStyle, name, version string) string {
	return style.beginMarker(name, version)
}

// SectionEndMarker returns the end-marker line for a section in the given style,
// without indentation or a trailing newline.
func SectionEndMarker(style MarkerStyle, name string) string {
	return style.endMarker(name)
}

// IsSectionMarkerLine reports whether line is a managed-section begin or end
// marker in the given style. Leading and trailing whitespace is ignored, so an
// indented marker — the form section markers take inside a YAML block — is
// recognised.
//
// It is the canonical "is this line an ownership marker?" predicate. Consumers
// that need to remove markers rather than parse sections (notably `gol eject
// task`, which must not carry a marker into the user-owned sibling) use it so
// there is exactly one definition of the marker grammar.
func IsSectionMarkerLine(line string, style MarkerStyle) bool {
	isBegin, isEnd, _, _ := classifyLine(line, style.delims())
	return isBegin || isEnd
}

// RenderSection renders a complete managed-section block: the begin marker line
// (carrying s.Hash when set), the section content, and the end marker line.
// Markers are emitted in canonical form (no indentation) and the returned text
// is newline-terminated. Content is written verbatim; a separating newline is
// inserted only when Content does not already end with one.
func RenderSection(style MarkerStyle, s ManagedSection) string {
	var b strings.Builder
	b.WriteString(style.stampedBeginMarker(s.Name, s.Version, s.Hash))
	b.WriteString("\n")
	b.WriteString(s.Content)
	if s.Content != "" && !strings.HasSuffix(s.Content, "\n") {
		b.WriteString("\n")
	}
	b.WriteString(style.endMarker(s.Name))
	b.WriteString("\n")
	return b.String()
}

// ParseManagedSections parses content and returns the ordered managed sections
// it contains, using the given marker style. Malformed input (e.g. a begin
// marker with no matching end marker, or an empty comment such as `<!-- -->`
// whose delimiters overlap) yields no section for that marker and never panics.
func ParseManagedSections(content string, style MarkerStyle) []ManagedSection {
	return ParseSectionDocument(content, style).Sections()
}

// sectionSegment is a parsed managed section together with the exact marker
// lines that delimited it, so the document can be re-emitted byte-for-byte.
type sectionSegment struct {
	section  ManagedSection
	beginRaw string
	endRaw   string
}

// docSegment is one piece of a parsed document: either raw (user-owned) text or
// a managed section. Exactly one of raw/section is populated.
type docSegment struct {
	raw     string
	section *sectionSegment
}

// SectionDocument is a parsed generated file split into ordered raw-text and
// managed-section segments. It supports byte-stable re-emission and in-place
// replacement of managed sections.
type SectionDocument struct {
	style    MarkerStyle
	segments []docSegment
}

// ParseSectionDocument parses content into a SectionDocument using the given
// marker style. The parse tolerates malformed markers: a begin marker without a
// matching end marker is retained as ordinary text rather than starting a
// section.
func ParseSectionDocument(content string, style MarkerStyle) *SectionDocument {
	p := &sectionParser{
		delims: style.delims(),
		lines:  splitKeepNewlines(content),
	}
	p.parse()
	return &SectionDocument{style: style, segments: p.segments}
}

// Style returns the marker style the document was parsed with.
func (d *SectionDocument) Style() MarkerStyle {
	return d.style
}

// Sections returns the ordered managed sections in the document.
func (d *SectionDocument) Sections() []ManagedSection {
	var out []ManagedSection
	for i := range d.segments {
		if d.segments[i].section != nil {
			out = append(out, d.segments[i].section.section)
		}
	}
	return out
}

// outsideText returns the document's raw text, every line outside its managed
// sections, in order.
func (d *SectionDocument) outsideText() string {
	var b strings.Builder
	for i := range d.segments {
		if d.segments[i].section == nil {
			b.WriteString(d.segments[i].raw)
		}
	}
	return b.String()
}

// Render re-emits the document. For an unmodified document the result is
// byte-identical to the parsed input.
func (d *SectionDocument) Render() string {
	var b strings.Builder
	for i := range d.segments {
		seg := d.segments[i]
		if seg.section == nil {
			b.WriteString(seg.raw)
			continue
		}
		b.WriteString(seg.section.beginRaw)
		b.WriteString(seg.section.section.Content)
		b.WriteString(seg.section.endRaw)
	}
	return b.String()
}

// ReplaceSection replaces the content (and version) of the first managed section
// whose name matches, regenerating its marker lines canonically while preserving
// the original indentation and line endings. It returns true if a matching
// section was found. The section keeps the content-hash stamp it already
// carried: it certifies the body golem wrote, so it stops matching once content
// differs and never vouches for content it did not stamp. Use
// replaceStampedSection to set a stamp.
func (d *SectionDocument) ReplaceSection(name, version, content string) bool {
	s := ManagedSection{Name: name, Version: version, Content: content}
	for i := range d.segments {
		if seg := d.segments[i].section; seg != nil && seg.section.Name == name {
			s.Hash = seg.section.Hash
			break
		}
	}
	return d.replaceStampedSection(s)
}

// replaceStampedSection is ReplaceSection for a section whose begin marker
// carries s.Hash (empty for none).
func (d *SectionDocument) replaceStampedSection(s ManagedSection) bool {
	for i := range d.segments {
		seg := d.segments[i].section
		if seg == nil || seg.section.Name != s.Name {
			continue
		}
		d.restamp(seg, s)
		return true
	}
	return false
}

// sectionSegments returns the managed sections of the document in order, for
// replacing one by its position rather than its name.
func (d *SectionDocument) sectionSegments() []*sectionSegment {
	var out []*sectionSegment
	for i := range d.segments {
		if seg := d.segments[i].section; seg != nil {
			out = append(out, seg)
		}
	}
	return out
}

// restamp replaces the section seg with s, regenerating its marker lines
// canonically while preserving their indentation and line endings.
func (d *SectionDocument) restamp(seg *sectionSegment, s ManagedSection) {
	seg.beginRaw = leadingIndent(seg.beginRaw) +
		d.style.stampedBeginMarker(s.Name, s.Version, s.Hash) + lineEnding(seg.beginRaw)
	seg.endRaw = leadingIndent(seg.endRaw) +
		d.style.endMarker(s.Name) + lineEnding(seg.endRaw)
	seg.section = s
}

// sectionParser accumulates document segments while scanning lines.
type sectionParser struct {
	delims   markerDelims
	lines    []string
	segments []docSegment
	buf      strings.Builder
}

// parse scans every line, emitting managed-section and raw-text segments.
func (p *sectionParser) parse() {
	i := 0
	for i < len(p.lines) {
		i = p.step(i)
	}
	p.flush()
}

// step processes the line at index i and returns the next index to scan.
func (p *sectionParser) step(i int) int {
	m := parseMarkerLine(p.lines[i], p.delims)
	if !m.isBegin {
		p.buf.WriteString(p.lines[i])
		return i + 1
	}
	end := findEndMarker(p.lines, i+1, m.name, p.delims)
	if end < 0 {
		// Missing end marker: treat the begin marker as ordinary text.
		p.buf.WriteString(p.lines[i])
		return i + 1
	}
	p.flush()
	seg := buildSection(p.lines, i, end, m)
	p.segments = append(p.segments, docSegment{section: &seg})
	return end + 1
}

// flush appends any buffered raw text as a segment and resets the buffer.
func (p *sectionParser) flush() {
	if p.buf.Len() == 0 {
		return
	}
	p.segments = append(p.segments, docSegment{raw: p.buf.String()})
	p.buf.Reset()
}

// findEndMarker returns the index of the first end marker matching name at or
// after from, or -1 if none exists.
func findEndMarker(lines []string, from int, name string, d markerDelims) int {
	for j := from; j < len(lines); j++ {
		_, isEnd, endName, _ := classifyLine(lines[j], d)
		if isEnd && endName == name {
			return j
		}
	}
	return -1
}

// buildSection constructs a sectionSegment from the begin/end marker line
// indices and the parsed begin marker, capturing the verbatim content between
// them.
func buildSection(lines []string, begin, end int, m markerLine) sectionSegment {
	var content strings.Builder
	for k := begin + 1; k < end; k++ {
		content.WriteString(lines[k])
	}
	return sectionSegment{
		section:  ManagedSection{Name: m.name, Version: m.version, Content: content.String(), Hash: m.hash},
		beginRaw: lines[begin],
		endRaw:   lines[end],
	}
}

// classifyLine inspects a single line and reports whether it is a begin or end
// marker for the given delimiters, along with the parsed name and version. A
// line that is not a marker returns all-false/empty.
//
// A line whose open and close delimiters OVERLAP — i.e. the trimmed body is
// shorter than the two delimiters together, as in the empty comments `<!-- -->`
// and `{{/* */}}` — carries no marker body at all and is reported as ordinary
// text. The guard is what keeps the documented "never panics" promise of
// ParseManagedSections: without it the body-slice in markerFields is taken with a negative
// bound. A legitimate marker can never be swallowed by it, because a marker body
// must hold at least the marker keyword and a section name, which is always
// longer than any style's close delimiter.
func classifyLine(line string, d markerDelims) (isBegin, isEnd bool, name, version string) {
	m := parseMarkerLine(line, d)
	return m.isBegin, m.isEnd, m.name, m.version
}

// markerLine is one parsed marker line. hash is the optional content-hash stamp
// of a begin marker: a fourth field that is not a well-formed stamp is ignored,
// exactly as every field past the version always was, so a marker stays
// recognised whatever trails it.
type markerLine struct {
	isBegin bool
	isEnd   bool
	name    string
	version string
	hash    string
}

// parseMarkerLine is classifyLine's full form, which also reports the content
// hash stamped in a begin marker.
func parseMarkerLine(line string, d markerDelims) markerLine {
	fields := markerFields(line, d)
	if len(fields) == 0 {
		return markerLine{}
	}
	switch fields[0] {
	case sectionEndKeyword:
		if len(fields) >= 2 {
			return markerLine{isEnd: true, name: fields[1]}
		}
	case sectionBeginKeyword:
		if len(fields) >= 3 {
			m := markerLine{isBegin: true, name: fields[1], version: fields[2]}
			if len(fields) >= 4 && isContentHash(fields[3]) {
				m.hash = fields[3]
			}
			return m
		}
	}
	return markerLine{}
}

// markerFields returns the whitespace-separated fields inside a marker comment
// for the given delimiters, or nil when line is not such a comment.
func markerFields(line string, d markerDelims) []string {
	body := strings.TrimSpace(line)
	if !strings.HasPrefix(body, d.open) {
		return nil
	}
	if d.close != "" && !strings.HasSuffix(body, d.close) {
		return nil
	}
	inner := strings.TrimPrefix(body, d.open)
	if d.close != "" {
		if len(inner) < len(d.close) {
			return nil
		}
		inner = inner[:len(inner)-len(d.close)]
	}
	return strings.Fields(inner)
}

// splitKeepNewlines splits s into lines while preserving their trailing newline
// characters, so that concatenating the result reproduces s exactly.
func splitKeepNewlines(s string) []string {
	if s == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// leadingIndent returns the leading run of spaces and tabs in s.
func leadingIndent(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// lineEnding returns the trailing line terminator of s ("\r\n", "\n", or "").
func lineEnding(s string) string {
	switch {
	case strings.HasSuffix(s, "\r\n"):
		return "\r\n"
	case strings.HasSuffix(s, "\n"):
		return "\n"
	default:
		return ""
	}
}
