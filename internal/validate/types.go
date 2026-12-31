// Package validate implements configuration, item frontmatter, cross-file,
// and source-document validation for kl.
package validate

import "fmt"

// Issue represents a single validation violation with file and 1-based line info.
type Issue struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// String formats an Issue as "file:line: [code] message" (or "file: [code] message" when line <= 0).
func (i Issue) String() string {
	if i.Line > 0 {
		return fmt.Sprintf("%s:%d: [%s] %s", i.File, i.Line, i.Code, i.Message)
	}
	return fmt.Sprintf("%s: [%s] %s", i.File, i.Code, i.Message)
}

// Result holds all issues collected during a validation run.
type Result struct {
	Issues []Issue `json:"issues"`
}

// OK reports whether validation completed with zero issues.
func (r Result) OK() bool {
	return len(r.Issues) == 0
}

// SourceConfig describes one entry under kl.yaml "sources".
type SourceConfig struct {
	Name         string
	Type         string
	Path         string
	Format       string
	IgnoreMacros []string
	Line         int
}

const CodeFormat = "code"

// SupportedReadFormat checks the formats understood by kl read.
func (s SourceConfig) SupportedReadFormat() bool {
	switch s.Format {
	case "", "confluence", "docx", "xlsx", "csv", "markdown", "pptx", CodeFormat:
		return true
	}
	return false
}

// LinkRule describes allowed source ("from") and target ("to") kinds for a link type.
type LinkRule struct {
	From []string
	To   []string
	Line int
}

// LimitsConfig holds optional resource limits from kl.yaml "limits".
type LimitsConfig struct {
	FileMB     int
	UnzipMB    int
	ZipRatio   int
	ZipEntries int
	Seconds    int
	MemoryMB   int
}

// TaskConfig holds the optional task settings. Only an explicit "internal"
// scope permits automatic execution. An omitted scope stays empty (external).
type TaskConfig struct {
	Scope         string
	AllowExternal bool   // Defaults to false, independent of order confirmation.
	SecretMode    string // Empty means omit. Only internal tasks may opt into mask.
	Command       []string
	Env           []string // Names only, never values.
	Seconds       int
	Retries       int // 0..2, defaults to 2.
	InputKB       int
	OutputKB      int
	Features      []string
	Mask          []string
}

// Config represents a parsed and validated kl.yaml configuration.
type Config struct {
	Version   int
	Project   string
	Sources   []SourceConfig
	Kinds     map[string]string
	IDs       string
	Links     map[string]LinkRule
	Templates string
	Output    string
	Limits    LimitsConfig
	Task      TaskConfig
	Trace     TraceConfig
	BaseDir   string
}

// Evidence represents one source citation in an item's frontmatter.
type Evidence struct {
	Source string `json:"source" yaml:"source"`
	Path   string `json:"path" yaml:"path"`
	SHA256 string `json:"sha256" yaml:"sha256"`
	Loc    string `json:"loc" yaml:"loc"`
	Quote  string `json:"quote" yaml:"quote"`
	Line   int    `json:"-" yaml:"-"`
}

// Link represents one directed link in an item's frontmatter.
type Link struct {
	Type string
	To   string
	Line int
}

// Item represents a parsed <ID>.md knowledge item.
type Item struct {
	File                   string
	ID                     string
	IDLine                 int
	Kind                   string
	KindLine               int
	Title                  string
	TitleLine              int
	VerificationStatus     string
	VerificationStatusLine int
	Basis                  string
	BasisLine              int
	Evidence               []Evidence
	Links                  []Link
	Body                   string
	BodyLine               int
}
