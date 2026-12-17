package main

// Salvage exports are review material. They never authorize live replacement.
// Artifact paths are relative to the export directory, never project paths.
type SalvageArtifact struct {
	Path         string `json:"path"`
	Kind         string `json:"kind"`
	Source       string `json:"source"`
	SourceSHA256 string `json:"source_sha256,omitempty"`
	OriginalPath string `json:"suggested_original_path,omitempty"`
	Confidence   string `json:"confidence"`
	Note         string `json:"note,omitempty"`
	Line         int64  `json:"line,omitempty"`
	Offset       int64  `json:"offset,omitempty"`
	Bytes        int64  `json:"bytes"`
	SHA256       string `json:"sha256"`
	Preview      string `json:"preview,omitempty"`
}

type SalvageResult struct {
	Mode         string            `json:"mode"`
	Source       string            `json:"source"`
	SourceSHA256 string            `json:"source_sha256,omitempty"`
	Folder       string            `json:"folder"`
	ReportPath   string            `json:"report_path"`
	ManifestPath string            `json:"manifest_path"`
	Complete     bool              `json:"complete"`
	Summary      []string          `json:"summary"`
	Warnings     []string          `json:"warnings"`
	Artifacts    []SalvageArtifact `json:"artifacts"`
}

type ProjectSalvageOptions struct {
	IncludeGit     bool
	HistoryCommits int
}
