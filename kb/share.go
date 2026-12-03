package kb

import "strings"

// SharedEntry is an allowlist for knowledge exchange. Instance identities,
// project/asset attribution, usage history and local filesystem paths are not
// part of this contract. Authors remain responsible for the reusable text they
// choose to publish; prose and scripts are not rewritten by export.
type SharedEntry struct {
	Code         string `json:"code"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	Category     string `json:"category"`
	CVE          string `json:"cve"`
	Component    string `json:"component"`
	Versions     string `json:"versions"`
	Severity     string `json:"severity"`
	Language     string `json:"language"`
	Source       string `json:"source"`
	SourceURL    string `json:"source_url,omitempty"`
	Description  string `json:"description"`
	Usage        string `json:"usage"`
	Content      string `json:"content,omitempty"`
	Verified     bool   `json:"verified"`
	VerifiedNote string `json:"verified_note,omitempty"`
	Tags         string `json:"tags"`
	Polarity     string `json:"polarity"`
	HasContent   bool   `json:"has_content"`
}

func ShareProjection(e Entry, content bool) SharedEntry {
	shared := SharedEntry{
		Code: e.Code, Title: e.Title, Kind: e.Kind, Category: e.Category,
		CVE: e.CVE, Component: e.Component, Versions: e.Versions,
		Severity: e.Severity, Language: e.Language, Source: e.Source,
		SourceURL: e.SourceURL, Description: e.Description, Usage: e.Usage,
		Verified: e.Verified, Tags: e.Tags, Polarity: e.Polarity,
		HasContent: strings.TrimSpace(e.Content) != "",
	}
	// Finding evidence notes often name the original client, host or record ID.
	// Keep the verification claim importable without publishing that local note.
	if e.Verified {
		shared.VerifiedNote = "Reference author marked verified; source-environment evidence is not included in shared exports."
	}
	if e.SourceFindingID != 0 || e.Source == "task" {
		shared.Source = "shared"
		shared.SourceURL = ""
	}
	if content {
		shared.Content = e.Content
	}
	return shared
}
