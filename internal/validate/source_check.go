package validate

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"kl/internal/model"
)

type docKey struct {
	source string
	path   string
}

func isTrustedDocumentStatus(status string) bool {
	return status == "ok" || status == "partial"
}

// ValidateAgainstDocuments verifies every item's evidence entries against
// saved model.Document read outputs:
//  1. (source, path) document exists and is not duplicated
//  2. document Status is trusted ("ok" or "partial")
//  3. document Ref.SHA256 matches evidence.sha256 exactly
//  4. block with Loc == evidence.loc exists in document
//  5. evidence.quote appears verbatim in that loc block's Text
//     (no whitespace/special-character normalization, no cross-loc matching)
func ValidateAgainstDocuments(items []*Item, docs []model.Document) []Issue {
	var issues []Issue

	byKey := make(map[docKey][]model.Document, len(docs))
	for _, d := range docs {
		k := docKey{source: d.Ref.Source, path: d.Ref.Path}
		byKey[k] = append(byKey[k], d)
	}

	dupKeys := make(map[docKey]int)
	var dupKeyList []docKey
	for k, list := range byKey {
		if len(list) > 1 {
			dupKeys[k] = len(list)
			dupKeyList = append(dupKeyList, k)
		}
	}
	sort.Slice(dupKeyList, func(i, j int) bool {
		if dupKeyList[i].source != dupKeyList[j].source {
			return dupKeyList[i].source < dupKeyList[j].source
		}
		return dupKeyList[i].path < dupKeyList[j].path
	})
	for _, k := range dupKeyList {
		issues = append(issues, Issue{
			File:    fmt.Sprintf("%s:%s", k.source, k.path),
			Line:    0,
			Code:    "source.duplicate_document",
			Message: fmt.Sprintf("duplicate source document for source=%q path=%q (%d copies)", k.source, k.path, dupKeys[k]),
		})
	}

	for _, it := range items {
		if it == nil {
			continue
		}
		for _, ev := range it.Evidence {
			if ev.Source == "" || ev.Path == "" {
				continue
			}
			k := docKey{source: ev.Source, path: ev.Path}
			if count, isDup := dupKeys[k]; isDup {
				issues = append(issues, Issue{
					File:    it.File,
					Line:    ev.Line,
					Code:    "source.duplicate_document",
					Message: fmt.Sprintf("ambiguous evidence: %d duplicate source documents for source=%q path=%q", count, ev.Source, ev.Path),
				})
				continue
			}
			list, ok := byKey[k]
			if !ok || len(list) == 0 {
				issues = append(issues, Issue{
					File:    it.File,
					Line:    ev.Line,
					Code:    "source.document_not_found",
					Message: fmt.Sprintf("source document not found for source=%q path=%q", ev.Source, ev.Path),
				})
				continue
			}
			doc := list[0]

			if !isTrustedDocumentStatus(doc.Status) {
				issues = append(issues, Issue{
					File:    it.File,
					Line:    ev.Line,
					Code:    "source.untrusted_document_status",
					Message: fmt.Sprintf("source document %s:%s has untrusted status %q (must be 'ok' or 'partial')", ev.Source, ev.Path, doc.Status),
				})
				continue
			}

			if ev.SHA256 != "" && doc.Ref.SHA256 != ev.SHA256 {
				issues = append(issues, Issue{
					File:    it.File,
					Line:    ev.Line,
					Code:    "source.sha256_mismatch",
					Message: fmt.Sprintf("sha256 mismatch for %s:%s (evidence=%q, document=%q)", ev.Source, ev.Path, ev.SHA256, doc.Ref.SHA256),
				})
			}

			if ev.Loc == "" {
				continue
			}
			var matchedBlocks []model.Block
			for _, b := range doc.Blocks {
				if b.Loc == ev.Loc {
					matchedBlocks = append(matchedBlocks, b)
				}
			}
			if len(matchedBlocks) == 0 {
				issues = append(issues, Issue{
					File:    it.File,
					Line:    ev.Line,
					Code:    "source.loc_not_found",
					Message: fmt.Sprintf("loc %q not found in %s:%s", ev.Loc, ev.Source, ev.Path),
				})
				continue
			}

			if ev.Quote != "" {
				found := false
				for _, b := range matchedBlocks {
					if strings.Contains(b.Text, ev.Quote) {
						found = true
						break
					}
				}
				if !found {
					issues = append(issues, Issue{
						File:    it.File,
						Line:    ev.Line,
						Code:    "source.quote_not_found",
						Message: fmt.Sprintf("quote %q not found verbatim at loc %q in %s:%s", ev.Quote, ev.Loc, ev.Source, ev.Path),
					})
				}
			}
		}
	}

	return issues
}

// LoadDocumentsDir loads all *.json model.Document files under dir (read-only).
// Symlinks, path escapes, invalid UTF-8, empty files, and malformed JSON are reported as issues.
func LoadDocumentsDir(dir string) ([]model.Document, []Issue) {
	var docs []model.Document
	var issues []Issue

	rootClean := filepath.Clean(dir)
	fi, err := os.Lstat(rootClean)
	if err != nil {
		return nil, []Issue{{
			File:    filepath.ToSlash(dir),
			Line:    0,
			Code:    "source.dir_error",
			Message: fmt.Sprintf("cannot stat documents directory: %v", err),
		}}
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, []Issue{{
			File:    filepath.ToSlash(dir),
			Line:    0,
			Code:    "source.symlink_rejected",
			Message: "symlink documents directory is not allowed",
		}}
	}
	if !fi.IsDir() {
		return nil, []Issue{{
			File:    filepath.ToSlash(dir),
			Line:    0,
			Code:    "source.not_dir",
			Message: "documents path is not a directory",
		}}
	}

	var jsonFiles []string
	err = filepath.WalkDir(rootClean, func(p string, d fs.DirEntry, walkErr error) error {
		norm := filepath.ToSlash(p)
		if walkErr != nil {
			issues = append(issues, Issue{
				File:    norm,
				Line:    0,
				Code:    "source.read_error",
				Message: fmt.Sprintf("cannot access path: %v", walkErr),
			})
			return nil
		}
		if !isPathInside(filepath.Clean(p), rootClean) {
			issues = append(issues, Issue{
				File:    norm,
				Line:    0,
				Code:    "source.path_escape",
				Message: "path escapes documents directory",
			})
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			issues = append(issues, Issue{
				File:    norm,
				Line:    0,
				Code:    "source.symlink_rejected",
				Message: "symlink inside documents directory is not allowed",
			})
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".json") {
			jsonFiles = append(jsonFiles, p)
		}
		return nil
	})
	if err != nil {
		issues = append(issues, Issue{
			File:    filepath.ToSlash(dir),
			Line:    0,
			Code:    "source.read_error",
			Message: fmt.Sprintf("failed to walk documents directory: %v", err),
		})
	}

	sort.Strings(jsonFiles)
	for _, p := range jsonFiles {
		norm := filepath.ToSlash(p)
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			issues = append(issues, Issue{
				File:    norm,
				Line:    0,
				Code:    "source.read_error",
				Message: fmt.Sprintf("cannot read document JSON: %v", readErr),
			})
			continue
		}
		if !utf8.Valid(data) {
			issues = append(issues, Issue{
				File:    norm,
				Line:    1,
				Code:    "source.invalid_utf8",
				Message: "document JSON has invalid UTF-8 encoding",
			})
			continue
		}
		if len(strings.TrimSpace(string(data))) == 0 {
			issues = append(issues, Issue{
				File:    norm,
				Line:    1,
				Code:    "source.empty_json",
				Message: "document JSON file is empty",
			})
			continue
		}
		var doc model.Document
		if unmarshalErr := json.Unmarshal(data, &doc); unmarshalErr != nil {
			issues = append(issues, Issue{
				File:    norm,
				Line:    1,
				Code:    "source.invalid_json",
				Message: fmt.Sprintf("invalid document JSON: %v", unmarshalErr),
			})
			continue
		}
		docs = append(docs, doc)
	}

	return docs, issues
}
