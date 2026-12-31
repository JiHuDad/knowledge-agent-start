package trace

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"kl/internal/mask"
	"kl/internal/model"
	"kl/internal/validate"
)

type docKey struct{ source, path string }

type sourceBlock struct {
	text, safe string
	mentions   []Mention
}

func (e *engine) skip(file, reason string) {
	e.result.Skipped = append(e.result.Skipped, Skipped{e.safe(file), reason})
}

func (e *engine) preflight(items []*validate.Item, docs []model.Document, issues []validate.Issue) {
	bad := map[string]bool{}
	flag := func(file, reason string) { bad[file] = true; e.skip(file, reason) }
	for _, v := range issues {
		flag(v.File, v.Code)
	}
	for _, v := range validate.ValidateAgainstDocuments(items, docs) {
		flag(v.File, v.Code)
	}
	count := map[docKey]int{}
	for _, d := range docs {
		count[docKey{d.Ref.Source, d.Ref.Path}]++
	}
	sources := map[string]string{}
	for _, s := range e.cfg.Sources {
		sources[s.Name] = s.Format
	}
	blocks := map[docKey]map[string][]sourceBlock{}
	docs = slices.Clone(docs)
	slices.SortFunc(docs, func(a, b model.Document) int {
		return cmp.Or(cmp.Compare(a.Ref.Source, b.Ref.Source), cmp.Compare(a.Ref.Path, b.Ref.Path))
	})
	for _, d := range docs {
		k := docKey{d.Ref.Source, d.Ref.Path}
		if count[k] != 1 {
			continue
		}
		format, known := sources[k.source]
		if !known || k.path == "" || (d.Status != "ok" && d.Status != "partial") || !shaPattern.MatchString(d.Ref.SHA256) {
			e.skip(k.source+":"+k.path, "source.invalid_or_untrusted")
			continue
		}
		if e.safe(k.source) != k.source || e.safe(k.path) != k.path {
			e.skip(k.source+":"+k.path, "source.sensitive")
			continue
		}
		// Exclude private-key continuations in document order before sorting.
		var clean []model.Block
		open := false
		for _, b := range d.Blocks {
			inside := open
			open = mask.PrivateKeyOpen(b.Text, open)
			if inside || open || mask.SecretLabel(b.Text) || slices.ContainsFunc(b.Headings, mask.SecretLabel) || e.safe(b.Loc) != b.Loc {
				e.skip(k.source+":"+k.path, "source.sensitive_block")
				continue
			}
			clean = append(clean, b)
		}
		slices.SortFunc(clean, func(a, b model.Block) int {
			return cmp.Or(cmp.Compare(a.Loc, b.Loc), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Text, b.Text))
		})
		d.Blocks = clean
		isCode := format == validate.CodeFormat
		var symbols map[int]*node
		if isCode {
			symbols = e.code(d)
		}
		blocks[k] = map[string][]sourceBlock{}
		for i, b := range clean {
			safe := e.safe(b.Text)
			start := len(e.result.Mentions)
			e.scanBlock(d.Ref, b, safe, symbols[i], isCode)
			blocks[k][b.Loc] = append(blocks[k][b.Loc], sourceBlock{b.Text, safe, e.result.Mentions[start:]})
		}
	}

	ids := map[string]int{}
	for _, it := range items {
		if it != nil {
			ids[it.ID]++
		}
	}
	valid := make([]*validate.Item, 0, len(items))
	for _, it := range items {
		if it == nil {
			e.skip("", "item.nil")
			continue
		}
		if ids[it.ID] > 1 {
			flag(it.File, "cross.duplicate_id")
		}
		if bad[it.File] {
			continue
		}
		if !e.validItem(it) {
			flag(it.File, "item.invalid")
			continue
		}
		valid = append(valid, it)
	}
	// Removing a target can invalidate an explicit frontmatter link in another item.
	for {
		for _, v := range validate.ValidateCross(valid, e.cfg) {
			flag(v.File, v.Code)
		}
		size := len(valid)
		valid = slices.DeleteFunc(valid, func(it *validate.Item) bool { return bad[it.File] })
		if len(valid) == size {
			break
		}
	}
	slices.SortFunc(valid, func(a, b *validate.Item) int { return cmp.Compare(a.ID, b.ID) })
	for _, it := range valid {
		evs := slices.Clone(it.Evidence)
		slices.SortFunc(evs, func(a, b validate.Evidence) int {
			return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Loc, b.Loc), cmp.Compare(a.Quote, b.Quote))
		})
		n := &node{end: End{Item: it.ID}, kind: it.Kind}
		if parts := e.patterns[it.Kind].FindStringSubmatch(it.ID); len(parts) > 1 {
			n.features = []string{parts[1]}
		}
		var hashes []string
		seen := map[string]bool{}
		refs := map[OrgRef]bool{}
		for _, ev := range evs {
			ev.Line = 0
			found := false
			for _, block := range blocks[docKey{ev.Source, ev.Path}][ev.Loc] {
				if !strings.Contains(block.text, ev.Quote) {
					continue
				}
				if !strings.Contains(block.safe, ev.Quote) || e.safe(ev.Quote) != ev.Quote || e.safe(ev.Loc) != ev.Loc {
					continue
				}
				found = true
				hashes = append(hashes, digest(block.text))
				for _, m := range block.mentions {
					seen[m.ID] = true
					if m.IDType == "org_id" {
						refs[OrgRef{m.Evidence, it.ID, m.ID}] = true
					}
				}
			}
			if !found {
				flag(it.File, "item.unavailable_or_sensitive_evidence")
				break
			}
			if len(ev.Quote) > len(n.evidence.Quote) {
				n.evidence = ev
			}
		}
		if bad[it.File] {
			continue
		}
		n.sourceHash = digest(struct {
			Evidence []validate.Evidence
			Blocks   []string
		}{evs, hashes})
		for ref := range refs {
			e.result.OrgRefs = append(e.result.OrgRefs, ref)
		}
		// Body text can only trigger a warning. It never creates a reference.
		for _, hit := range e.ids(e.safe(it.Body)) {
			if hit.typ != "similar_id" && !seen[hit.id] {
				e.result.Warnings = append(e.result.Warnings, Warning{"body_only_reference", it.ID, hit.id})
				seen[hit.id] = true
			}
		}
		e.items[it.ID] = n
		e.nodes = append(e.nodes, n)
	}
}

// Files go through validate.LoadItemsDir. Also guard typed callers and require
// traceable evidence even for an item whose basis is unknown.
func (e *engine) validItem(it *validate.Item) bool {
	if !validate.MatchID(e.cfg, it.Kind, it.ID) || e.safe(it.ID) != it.ID ||
		len(it.Evidence) == 0 || strings.TrimSpace(it.Title) == "" ||
		(it.File != "" && filepath.Base(it.File) != it.ID+".md") {
		return false
	}
	if it.VerificationStatus != "unverified_candidate" && it.VerificationStatus != "verified" {
		return false
	}
	if it.Basis != "fact" && it.Basis != "hypothesis" && !(it.Basis == "unknown" && strings.TrimSpace(it.Body) != "") {
		return false
	}
	for _, ev := range it.Evidence {
		if ev.Source == "" || ev.Path == "" || !shaPattern.MatchString(ev.SHA256) || strings.TrimSpace(ev.Loc) == "" || strings.TrimSpace(ev.Quote) == "" {
			return false
		}
	}
	for _, l := range it.Links {
		if _, ok := e.cfg.Links[l.Type]; !ok || l.To == "" {
			return false
		}
	}
	return true
}
