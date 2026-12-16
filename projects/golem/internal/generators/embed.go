package generators

import "embed"

// TemplatesFS embeds all template files under templates/.
// The "all:" prefix ensures files starting with _ or . are included.
//
//go:embed all:templates
var TemplatesFS embed.FS

// MustLoadTemplate reads a template file from the embedded filesystem.
// It panics if the file cannot be read, which is appropriate since
// embedded files are compiled into the binary.
func MustLoadTemplate(path string) string {
	data, err := TemplatesFS.ReadFile(path)
	if err != nil {
		panic("generators: embedded template not found: " + path)
	}
	return string(data)
}
