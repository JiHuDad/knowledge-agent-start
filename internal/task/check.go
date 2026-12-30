package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"kl/internal/model"
	"kl/internal/validate"
)

const unclassifiedFeature = "미분류"

func issue(o Order, code, message string) validate.Issue {
	return validate.Issue{File: o.ID, Code: "task." + code, Message: message}
}

// Check validates the envelope first, then isolates failures to individual
// items. It never writes files or assigns a final ID.
func Check(o Order, doc model.Document, cfg *validate.Config, answer []byte) ([]Draft, []UnclassifiedItem, []RejectedItem, []validate.Issue) {
	items, err := decodeAnswer(answer)
	if err != nil {
		return nil, nil, nil, []validate.Issue{issue(o, "answer", err.Error())}
	}
	blocks, err := indexBlocks(o, doc, cfg)
	if err != nil {
		return nil, nil, nil, []validate.Issue{issue(o, "order", err.Error())}
	}
	var drafts []Draft
	var unclassified []UnclassifiedItem
	var rejected []RejectedItem
	var issues []validate.Issue
	for i, raw := range items {
		d, err := checkItem(raw, doc, cfg, blocks)
		d.index = i + 1
		switch {
		case err != nil:
			r := RejectedItem{Number: len(rejected) + 1, Index: d.index, Title: d.Title, Kind: d.Kind, Feature: d.Feature, Reason: err.Error()}
			rejected = append(rejected, r)
			issues = append(issues, issue(o, "item", fmt.Sprintf("items[%d]: %s", r.Index, r.Reason)))
		case d.Feature == unclassifiedFeature:
			unclassified = append(unclassified, d.unclassified())
		default:
			drafts = append(drafts, d)
		}
	}
	return drafts, unclassified, rejected, issues
}

func checkItem(raw []byte, doc model.Document, cfg *validate.Config, blocks map[string]blockPair) (Draft, error) {
	d, err := decodeItem(raw)
	if err == nil {
		err = d.verify(cfg, doc.Ref, blocks)
	}
	if err == nil && d.Feature != unclassifiedFeature {
		// Saving validates again with the allocated number.
		_, _, err = d.candidate(cfg, doc, 1)
	}
	return d, err
}

func (d Draft) unclassified() UnclassifiedItem {
	return UnclassifiedItem{
		Title: d.Title, Kind: d.Kind, Basis: d.Basis, Body: d.Body,
		Evidence: d.Evidence, Reason: "설정된 기능 중 일치하는 항목이 없음",
	}
}

// Each space separator becomes one ASCII space. Line boundaries stay intact.
func foldSpaces(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || unicode.Is(unicode.Zs, r) {
			return ' '
		}
		return r
	}, s)
}

// Map the match back by rune count, since a separator may span several bytes.
func sourceQuote(pair blockPair, quote string) (string, bool) {
	if strings.TrimSpace(quote) == "" || strings.Contains(quote, "[가림:") {
		return "", false
	}
	text := pair.original.Text
	if strings.Contains(text, quote) && strings.Contains(pair.masked, quote) {
		return quote, true
	}
	q := foldSpaces(quote)
	before, _, ok := strings.Cut(foldSpaces(text), q)
	if !ok || !strings.Contains(foldSpaces(pair.masked), q) {
		return "", false
	}
	start := utf8.RuneCountInString(before)
	return string([]rune(text)[start : start+utf8.RuneCountInString(q)]), true
}

type blockPair struct {
	original  model.Block
	masked    string
	ambiguous bool
}

func indexBlocks(o Order, doc model.Document, cfg *validate.Config) (map[string]blockPair, error) {
	if cfg == nil || (doc.Status != "ok" && doc.Status != "partial") {
		return nil, errors.New("missing configuration or untrusted document")
	}
	if o.Ref != (model.SourceRef{}) && o.Ref != doc.Ref {
		return nil, errors.New("order source mismatch")
	}
	if o.DocSHA256 != "" {
		hash, err := documentHash(doc)
		if err != nil || hash != o.DocSHA256 {
			return nil, errors.New("document changed since make")
		}
	}
	m, err := documentMask(cfg, doc.Ref)
	if err != nil {
		return nil, err
	}
	// A sensitive sheet name may have been masked. Resolve it back to the
	// original location only when that mapping is unambiguous.
	index := make(map[string]blockPair, len(o.Blocks))
	for _, b := range o.Blocks {
		_, duplicate := index[b.Loc]
		index[b.Loc] = blockPair{masked: b.Text, ambiguous: duplicate}
	}
	for _, b := range doc.Blocks {
		loc, _ := m.Text(b.Loc)
		if pair, ok := index[loc]; ok {
			pair.ambiguous = pair.ambiguous || pair.original.Loc != ""
			pair.original = b
			index[loc] = pair
		}
	}
	return index, nil
}

func (d *Draft) verify(cfg *validate.Config, ref model.SourceRef, blocks map[string]blockPair) error {
	if _, ok := cfg.Kinds[d.Kind]; !ok || strings.TrimSpace(d.Kind) == "" {
		return errors.New("unknown kind")
	}
	if d.Feature != unclassifiedFeature && (strings.TrimSpace(d.Feature) == "" || !slices.Contains(cfg.Task.Features, d.Feature)) {
		return errors.New("unknown feature")
	}
	if strings.TrimSpace(d.Title) == "" {
		return errors.New("missing title")
	}
	switch d.Basis {
	case "fact", "hypothesis":
		if len(d.Evidence) == 0 {
			return errors.New("missing evidence")
		}
	case "unknown":
		if strings.TrimSpace(d.Body) == "" {
			return errors.New("missing reason for unknown")
		}
	default:
		return errors.New("invalid basis")
	}
	for i, e := range d.Evidence {
		pair, ok := blocks[e.Loc]
		if !ok || pair.ambiguous || strings.TrimSpace(pair.original.Loc) == "" {
			return fmt.Errorf("evidence[%d]: missing or ambiguous loc in order or source", i+1)
		}
		q, ok := sourceQuote(pair, e.Quote)
		if !ok {
			return fmt.Errorf("evidence[%d]: expected verbatim unmasked quote in both blocks", i+1)
		}
		if q != pair.original.Text {
			n := 0
			for _, c := range q {
				if unicode.IsLetter(c) || unicode.IsDigit(c) {
					n++
				}
			}
			if n < 4 {
				return fmt.Errorf("evidence[%d]: partial quote needs four letters or digits", i+1)
			}
		}
		d.Evidence[i] = validate.Evidence{
			Source: ref.Source, Path: ref.Path, SHA256: ref.SHA256,
			Loc: pair.original.Loc, Quote: q,
		}
	}
	return nil
}
