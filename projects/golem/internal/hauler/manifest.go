package hauler

import (
	"bytes"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

const (
	// HaulerKindCharts identifies a Charts document.
	HaulerKindCharts = "Charts"
	// HaulerKindImages identifies an Images document.
	HaulerKindImages = "Images"
)

// ---------------------------------------------------------------------------
// Hauler manifest types (content.hauler.cattle.io/v1)
// ---------------------------------------------------------------------------

// HaulerDocument is a generic wrapper used to inspect the kind of a hauler
// YAML document before unmarshalling into a concrete type.
type HaulerDocument struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   HaulerMetadata `yaml:"metadata"`
}

// HaulerMetadata holds metadata common to all hauler document kinds.
type HaulerMetadata struct {
	Name        string            `yaml:"name"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

// HaulerCharts represents a Charts hauler document.
type HaulerCharts struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   HaulerMetadata `yaml:"metadata"`
	Spec       struct {
		Charts []HaulerChart `yaml:"charts"`
	} `yaml:"spec"`
}

// HaulerChart is a single Helm chart reference inside a Charts document.
type HaulerChart struct {
	Name    string `yaml:"name"`
	RepoURL string `yaml:"repoURL"`
	Version string `yaml:"version"`
}

// HaulerImages represents an Images hauler document.
type HaulerImages struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   HaulerMetadata `yaml:"metadata"`
	Spec       struct {
		Images []HaulerImage `yaml:"images"`
	} `yaml:"spec"`
}

// HaulerImage is a single container image reference inside an Images document.
type HaulerImage struct {
	Name string `yaml:"name"`
}

// ---------------------------------------------------------------------------
// Parsed component result
// ---------------------------------------------------------------------------

// ComponentManifest holds the parsed result of a multi-document hauler
// manifest, split by resource kind.
type ComponentManifest struct {
	Charts []HaulerChart
	Images []HaulerImage
}

// ---------------------------------------------------------------------------
// Parsing
// ---------------------------------------------------------------------------

// ParseHaulerManifest splits a multi-document YAML byte slice into its
// constituent Charts and Images entries.
func ParseHaulerManifest(data []byte) (*ComponentManifest, error) {
	result := &ComponentManifest{}
	decoder := yaml.NewDecoder(bytes.NewReader(data))

	for {
		if err := decodeNextHaulerDoc(decoder, result); err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
	}

	return result, nil
}

// decodeNextHaulerDoc reads the next YAML document from the decoder and
// appends its contents into the appropriate slice on result.
func decodeNextHaulerDoc(decoder *yaml.Decoder, result *ComponentManifest) error {
	var raw yaml.Node
	if err := decoder.Decode(&raw); err != nil {
		return err //nolint:wrapcheck // io.EOF must propagate unwrapped
	}

	var doc HaulerDocument
	if err := raw.Decode(&doc); err != nil {
		return fmt.Errorf("inspecting hauler document kind: %w", err)
	}

	return unmarshalHaulerKind(&raw, doc.Kind, result)
}

// unmarshalHaulerKind decodes a raw YAML node into the concrete hauler type
// identified by kind and appends the entries to result.
func unmarshalHaulerKind(raw *yaml.Node, kind string, result *ComponentManifest) error {
	switch kind {
	case HaulerKindCharts:
		var charts HaulerCharts
		if err := raw.Decode(&charts); err != nil {
			return fmt.Errorf("parsing hauler Charts document: %w", err)
		}
		result.Charts = append(result.Charts, charts.Spec.Charts...)

	case HaulerKindImages:
		var images HaulerImages
		if err := raw.Decode(&images); err != nil {
			return fmt.Errorf("parsing hauler Images document: %w", err)
		}
		result.Images = append(result.Images, images.Spec.Images...)

	default:
		// Skip kinds build haul does not collect (Files, for example) so a
		// manifest that carries them still parses.
		return nil
	}

	return nil
}
