// Package task prepares masked extraction orders and verifies offline answers.
package task

import (
	"encoding/json"

	"kl/internal/mask"
	"kl/internal/model"
	"kl/internal/validate"
)

type HeaderRef struct {
	Loc  string `json:"loc"`
	Text string `json:"text"`
}
type OrderBlock struct {
	model.Block
	ColHeaders []HeaderRef `json:"col_headers,omitempty"`
	RowHeaders []HeaderRef `json:"row_headers,omitempty"`
	FirstRow   []HeaderRef `json:"first_row,omitempty"`
	FirstCol   []HeaderRef `json:"first_col,omitempty"`
}

// Order is local metadata. Only the corresponding order-<n>.md goes to the CLI.
type Order struct {
	ID          string          `json:"id"`
	Ref         model.SourceRef `json:"ref"`
	Part        int             `json:"part"`
	Parts       int             `json:"parts"`
	DocSHA256   string          `json:"doc_sha256"`
	InputSHA256 string          `json:"input_sha256"`
	Blocks      []OrderBlock    `json:"blocks"`
}

type Skipped struct {
	Ref    model.SourceRef `json:"ref"`
	Loc    string          `json:"loc"`
	Reason string          `json:"reason"`
}

// Secret exclusions have a location-only reference, even on disk.
func (s Skipped) MarshalJSON() ([]byte, error) {
	type skipped Skipped
	if s.Reason != "secret" {
		return json.Marshal(skipped(s))
	}
	type location struct {
		Source string `json:"source"`
		Path   string `json:"path"`
	}
	return json.Marshal(struct {
		skipped
		Ref location `json:"ref"`
	}{skipped(s), location{s.Ref.Source, s.Ref.Path}})
}

// Attempts counts checked answers. A failed CLI invocation consumes no attempt.
type State struct {
	DurationMS   int64              `json:"duration_ms"` // cumulative CLI time, including retries
	Phase        string             `json:"phase"`
	Attempts     int                `json:"attempts"`
	Command      []string           `json:"command"`
	ItemIDs      []string           `json:"item_ids"`
	Reservations []reservation      `json:"reservations,omitempty"`
	Reprocess    []string           `json:"reprocess,omitempty"`
	Unclassified []UnclassifiedItem `json:"unclassified"`
	Rejected     []RejectedItem     `json:"rejected"`
	Withdrawn    []WithdrawnItem    `json:"withdrawn"`
	Unrequested  []UnrequestedItem  `json:"unrequested"`
	ResultHashes []string           `json:"result_hashes,omitempty"`
	Issues       []validate.Issue   `json:"issues"`
	UnusedBlocks []UnusedBlock      `json:"unused_blocks"`
	UsedLocs     []string           `json:"used_locs,omitempty"`
	ResultSHA256 string             `json:"result_sha256,omitempty"`
	Failure      string             `json:"failure,omitempty"`
}

// Reservations survive interrupted writes and missing files. Only verified
// files appear in ItemIDs. The digest covers the entire validated Markdown.
type reservation struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

type Summary struct {
	DurationMS   int64            `json:"duration_ms"`
	Read         ReadStats        `json:"read"`
	States       map[string]State `json:"states"`
	UnusedBlocks []UnusedBlock    `json:"unused_blocks"`
	UnusedCount  int              `json:"unused_count"`
	Orders       []Order          `json:"orders"`
	Skipped      []Skipped        `json:"skipped"`
	Masked       map[string]int   `json:"masked"`
}

// Draft has passed candidate validation. Number allocation belongs to saving.
type Draft struct {
	index, number                     int // original item index and retry number (if any)
	Kind, Feature, Title, Basis, Body string
	Evidence                          []validate.Evidence
}

type WithdrawnItem struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

type UnrequestedItem struct {
	Attempt int    `json:"attempt"`
	Index   int    `json:"index"`
	Number  int    `json:"number,omitempty"`
	Title   string `json:"title,omitempty"`
	Reason  string `json:"reason"`
}

type RejectedItem struct {
	Number  int    `json:"number"`
	Index   int    `json:"index"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Feature string `json:"feature"`
	Reason  string `json:"reason"`
}

type UnclassifiedItem struct {
	Title    string              `json:"title"`
	Kind     string              `json:"kind"`
	Basis    string              `json:"basis"`
	Body     string              `json:"body"`
	Evidence []validate.Evidence `json:"evidence"`
	Reason   string              `json:"reason"`
}

// Keep the local JSON schema independent of validate.Evidence's parser fields.
func (u UnclassifiedItem) MarshalJSON() ([]byte, error) {
	type item UnclassifiedItem
	var evidence []citation
	for _, e := range u.Evidence {
		evidence = append(evidence, citation{e.Source, e.Path, e.SHA256, e.Loc, e.Quote})
	}
	return json.Marshal(struct {
		item
		Evidence []citation `json:"evidence"`
	}{item(u), evidence})
}

type UnusedBlock struct {
	Source   string   `json:"source"`
	Path     string   `json:"path"`
	Loc      string   `json:"loc"`
	Kind     string   `json:"kind"`
	Text     string   `json:"text"`
	Headings []string `json:"headings"`
}

// UnusedBlocks runs once per document over the combined Check results of all
// parts. Rejected citations do not count.
func UnusedBlocks(doc model.Document, drafts []Draft, unclassified []UnclassifiedItem) []UnusedBlock {
	if mask.SecretLabel(baseName(doc.Ref)) {
		return nil
	}
	used := make(map[string]bool)
	mark := func(evidence []validate.Evidence) {
		for _, e := range evidence {
			if e.Source == doc.Ref.Source && e.Path == doc.Ref.Path && e.SHA256 == doc.Ref.SHA256 {
				used[e.Loc] = true
			}
		}
	}
	for _, d := range drafts {
		mark(d.Evidence)
	}
	for _, u := range unclassified {
		mark(u.Evidence)
	}
	r := redactor{&mask.Masker{}, make(map[string]int)}
	prepared, _ := r.prepare(doc, "omit", nil)
	return unusedByLoc(doc.Ref, prepared.blocks, used)
}

func unusedByLoc(ref model.SourceRef, blocks []preparedBlock, used map[string]bool) []UnusedBlock {
	var unused []UnusedBlock
	for _, b := range blocks {
		if !used[b.loc] {
			unused = append(unused, UnusedBlock{ref.Source, ref.Path, b.loc, b.Kind, b.Text, b.Headings})
		}
	}
	return unused
}
