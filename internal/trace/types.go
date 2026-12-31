// Package trace derives review candidates from validated items and saved read documents.
package trace

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"kl/internal/validate"
)

type End struct {
	Item   string `json:"item,omitempty" yaml:"item,omitempty"`
	Symbol string `json:"symbol,omitempty" yaml:"symbol,omitempty"`
}

func (e End) String() string { return e.Item + e.Symbol }

type Candidate struct {
	ID                 string              `json:"id" yaml:"id"`
	Type               string              `json:"type" yaml:"type"`
	Ends               []End               `json:"ends" yaml:"ends,omitempty"`
	Origin             string              `json:"origin" yaml:"origin"`
	Basis              string              `json:"basis" yaml:"basis"`
	VerificationStatus string              `json:"verification_status" yaml:"verification_status"`
	Evidence           []validate.Evidence `json:"evidence" yaml:"evidence"`
	Reason             string              `json:"reason" yaml:"reason"`
	Coverage           string              `json:"coverage,omitempty" yaml:"coverage,omitempty"`
	MissingID          string              `json:"missing_id,omitempty" yaml:"missing_id,omitempty"`
	SourceSHA256       string              `json:"source_sha256,omitempty" yaml:"source_sha256,omitempty"`
	CandidateSHA256    string              `json:"candidate_sha256,omitempty" yaml:"candidate_sha256,omitempty"`
}

// MarshalYAML uses the design's directed from/to notation for links.
func (c Candidate) MarshalYAML() (any, error) {
	type fields Candidate
	if !strings.HasPrefix(c.ID, "LNK-") {
		return fields(c), nil
	}
	if len(c.Ends) != 2 {
		return nil, fmt.Errorf("expected two link ends")
	}
	from, to := c.Ends[0], c.Ends[1]
	c.Ends = nil
	return struct {
		fields `yaml:",inline"`
		From   string `yaml:"from"`
		To     string `yaml:"to"`
	}{fields(c), from.String(), to.String()}, nil
}

// Hash only fixed-schema data. Evidence line numbers and the digest itself
// are not part of the JSON representation being hashed.
func digest(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func CandidateSHA256(c Candidate) string {
	c.CandidateSHA256 = ""
	return digest(c)
}

func candidate(prefix, typ, origin, basis, reason string, ends []End, evidence ...validate.Evidence) Candidate {
	id := prefix + "-" + digest(struct {
		Type string
		Ends []End
	}{typ, ends})[:12]
	c := Candidate{ID: id, Type: typ, Ends: ends, Origin: origin, Basis: basis, VerificationStatus: "unverified_candidate", Evidence: evidence, Reason: reason}
	if origin == "rule:R7" {
		c.Coverage = "none"
	}
	return c
}

type Decision struct {
	ID              string `json:"id" yaml:"id"`
	Decision        string `json:"decision" yaml:"decision"`
	By              string `json:"by" yaml:"by"`
	Date            string `json:"date" yaml:"date"`
	CandidateSHA256 string `json:"candidate_sha256" yaml:"candidate_sha256"`
	Reason          string `json:"reason,omitempty" yaml:"reason,omitempty"`
}

// A mention records an occurrence, independently of any relation or review.
type Mention struct {
	validate.Evidence `yaml:",inline"`
	ID                string `json:"id" yaml:"id"`
	IDType            string `json:"id_type" yaml:"id_type"`
	ValidItem         bool   `json:"valid_item" yaml:"valid_item"`
	BlockKind         string `json:"block_kind" yaml:"block_kind"`
	Symbol            string `json:"symbol,omitempty" yaml:"symbol,omitempty"`
	Context           string `json:"context" yaml:"context"`
	HasLinkMarker     bool   `json:"has_link_marker" yaml:"has_link_marker"`
	TableRow          string `json:"table_row,omitempty" yaml:"table_row,omitempty"`
	blockHash         string
}

type SimilarID struct {
	validate.Evidence
	Token string `json:"token"`
}

type AbbreviatedID struct {
	validate.Evidence
	Token string `json:"token"`
}

type TableRow struct {
	Source string   `json:"source"`
	Path   string   `json:"path"`
	SHA256 string   `json:"sha256"`
	Loc    string   `json:"loc"`
	RowIDs []string `json:"row_ids"`
}

type OrgRef struct {
	validate.Evidence
	Item  string `json:"item"`
	OrgID string `json:"org_id"`
}

type Warning struct {
	Type string `json:"type"`
	Item string `json:"item"`
	ID   string `json:"id"`
}

type Pending struct {
	From    End      `json:"from"`
	To      End      `json:"to"`
	Choices []string `json:"choices"`
}

type Skipped struct {
	File   string `json:"file"`
	Reason string `json:"reason"`
}

type Result struct {
	Mentions       []Mention       `json:"mentions"`
	SimilarIDs     []SimilarID     `json:"similar_ids"`
	AbbreviatedIDs []AbbreviatedID `json:"abbreviated_ids"`
	TableRows      []TableRow      `json:"table_rows"`
	OrgRefs        []OrgRef        `json:"org_refs"`
	Warnings       []Warning       `json:"warnings"`
	Waived         []Candidate     `json:"waived"`
	Groups         []Candidate     `json:"groups"`
	Links          []Candidate     `json:"links"`
	Mismatches     []Candidate     `json:"mismatches"`
	Questions      []Pending       `json:"questions"`
	Skipped        []Skipped       `json:"skipped"`
	Unmatched      []string        `json:"unmatched_code_features"`
	NotEvaluated   []string        `json:"not_evaluated"`
	Accepted       []Decision      `json:"accepted"`
	Rejected       []Decision      `json:"rejected"`
	Recheck        []Decision      `json:"recheck"`
	Counts         map[string]int  `json:"counts"`
}

func (r Result) Findings() bool {
	return len(r.Mismatches)+len(r.Questions)+len(r.Recheck)+len(r.Skipped) > 0
}
