package validate

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"kl/internal/model"
)

// Options configures a full validation run.
type Options struct {
	ConfigPath string
	ItemsDir   string
	DocsDir    string
	Docs       []model.Document
}

// Run executes config validation, item validation, cross-file validation,
// and (when DocsDir or Docs is provided) source-document cross-checking.
// It never stops at the first error and collects all violations.
func Run(opts Options) Result {
	var res Result

	var cfg *Config
	if opts.ConfigPath != "" {
		c, cfgIssues := LoadConfig(opts.ConfigPath)
		res.Issues = append(res.Issues, cfgIssues...)
		cfg = c
	}

	var items []*Item
	if opts.ItemsDir != "" {
		loaded, itemIssues := LoadItemsDir(opts.ItemsDir, cfg)
		res.Issues = append(res.Issues, itemIssues...)
		items = loaded
	}

	if len(items) > 0 {
		res.Issues = append(res.Issues, ValidateCross(items, cfg)...)
	}

	var docs []model.Document
	if opts.DocsDir != "" {
		loadedDocs, docIssues := LoadDocumentsDir(opts.DocsDir)
		res.Issues = append(res.Issues, docIssues...)
		docs = append(docs, loadedDocs...)
	}
	if len(opts.Docs) > 0 {
		docs = append(docs, opts.Docs...)
	}

	if (opts.DocsDir != "" || len(opts.Docs) > 0) && len(items) > 0 {
		res.Issues = append(res.Issues, ValidateAgainstDocuments(items, docs)...)
	}

	return res
}

// LoadItemsDir reads and validates all *.md item files under dir (read-only).
// Symlinks and path escapes are rejected and reported as issues.
func LoadItemsDir(dir string, cfg *Config) ([]*Item, []Issue) {
	var items []*Item
	var issues []Issue

	rootClean := filepath.Clean(dir)
	fi, err := os.Lstat(rootClean)
	if err != nil {
		return nil, []Issue{{
			File:    filepath.ToSlash(dir),
			Line:    0,
			Code:    "item.dir_error",
			Message: fmt.Sprintf("cannot stat items directory: %v", err),
		}}
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, []Issue{{
			File:    filepath.ToSlash(dir),
			Line:    0,
			Code:    "item.symlink_rejected",
			Message: "symlink items directory is not allowed",
		}}
	}
	if !fi.IsDir() {
		return nil, []Issue{{
			File:    filepath.ToSlash(dir),
			Line:    0,
			Code:    "item.not_dir",
			Message: "items path is not a directory",
		}}
	}

	var mdFiles []string
	err = filepath.WalkDir(rootClean, func(p string, d fs.DirEntry, walkErr error) error {
		norm := filepath.ToSlash(p)
		if walkErr != nil {
			issues = append(issues, Issue{
				File:    norm,
				Line:    0,
				Code:    "item.read_error",
				Message: fmt.Sprintf("cannot access path: %v", walkErr),
			})
			return nil
		}
		if !isPathInside(filepath.Clean(p), rootClean) {
			issues = append(issues, Issue{
				File:    norm,
				Line:    0,
				Code:    "item.path_escape",
				Message: "path escapes items directory",
			})
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			issues = append(issues, Issue{
				File:    norm,
				Line:    0,
				Code:    "item.symlink_rejected",
				Message: "symlink inside items directory is not allowed",
			})
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.EqualFold(d.Name(), ".DS_Store") || strings.EqualFold(d.Name(), "Thumbs.db") {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".md") {
			mdFiles = append(mdFiles, p)
		} else {
			issues = append(issues, Issue{
				File:    norm,
				Line:    0,
				Code:    "item.unexpected_file",
				Message: fmt.Sprintf("unexpected non-.md file %q in items directory", d.Name()),
			})
		}
		return nil
	})
	if err != nil {
		issues = append(issues, Issue{
			File:    filepath.ToSlash(dir),
			Line:    0,
			Code:    "item.read_error",
			Message: fmt.Sprintf("failed to walk items directory: %v", err),
		})
	}

	sort.Strings(mdFiles)
	for _, p := range mdFiles {
		it, itIssues := ValidateItemFile(p, cfg)
		issues = append(issues, itIssues...)
		if it != nil {
			items = append(items, it)
		}
	}

	return items, issues
}
