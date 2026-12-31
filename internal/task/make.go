package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"kl/internal/mask"
	"kl/internal/model"
	"kl/internal/validate"
)

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func documentHash(doc model.Document) (string, error) {
	data, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	return digest(data), nil
}

func inputLimit(cfg *validate.Config) int {
	kb := cfg.Task.InputKB
	if kb == 0 {
		kb = 200
	}
	if kb < 0 || kb > math.MaxInt/1024 {
		return 0
	}
	return kb * 1024
}

func codeDocument(sources []validate.SourceConfig, doc model.Document) bool {
	for _, src := range sources {
		if src.Name == doc.Ref.Source && src.Format == validate.CodeFormat {
			return true
		}
	}
	for _, block := range doc.Blocks {
		if !strings.HasPrefix(block.Kind, "code_") {
			return false
		}
	}
	return len(doc.Blocks) > 0
}

// plan regenerates the exact masked inputs before inspecting any saved answers.
func (b *batch) plan(docs []model.Document) (Summary, error) {
	cfg, inputs := b.cfg, b.inputs
	b.prepared = make(map[model.SourceRef]preparedDocument)
	var result Summary
	if !cfg.Task.ValidSecretMode() {
		return result, errors.New("task: invalid secret_mode or scope")
	}
	limit := inputLimit(cfg)
	if limit == 0 {
		return result, errors.New("task: invalid input_kb")
	}
	tmpl, err := loadTemplate(cfg)
	if err != nil {
		return result, err
	}
	if _, err := mask.New(cfg.Task.Mask); err != nil {
		return result, err
	}
	result.Masked = make(map[string]int)
	for _, doc := range docs {
		// A secret file name can label otherwise unmarked values in the file.
		// Keep only an opaque location and never create an executable order.
		if mask.SecretLabel(baseName(doc.Ref)) {
			safe := model.SourceRef{Source: doc.Ref.Source, Path: orderID(doc.Ref, 0)}
			result.Skipped = append(result.Skipped, Skipped{safe, "filename", "secret"})
			b.prepared[safe] = preparedDocument{omitted: true}
			continue
		}
		if codeDocument(cfg.Sources, doc) {
			result.Skipped = append(result.Skipped, Skipped{doc.Ref, "document", "not_applicable"})
			continue
		}
		if doc.Status != "ok" && doc.Status != "partial" || len(doc.Blocks) == 0 {
			reason := doc.Status
			switch reason {
			case "ok", "partial":
				reason = "empty"
			case "":
				reason = "missing_status"
			}
			result.Skipped = append(result.Skipped, Skipped{doc.Ref, "document", reason})
			continue
		}
		m, err := documentMask(cfg, doc.Ref)
		if err != nil {
			return result, err
		}
		r := redactor{m, result.Masked}
		p, err := r.expand(tmpl, cfg, doc)
		if err != nil {
			return result, err
		}
		prepared, excluded := r.prepare(doc, cfg.Task.SecretMode, cfg.Sources)
		b.prepared[doc.Ref] = prepared
		result.Skipped = append(result.Skipped, excluded...)
		parts, skipped, err := split(doc.Ref, prepared.blocks, doc.Cells, p, limit)
		if err != nil {
			return result, err
		}
		result.Skipped = append(result.Skipped, skipped...)
		hash, err := documentHash(doc)
		if err != nil {
			return result, err
		}
		for i, part := range parts {
			o := Order{
				ID: orderID(doc.Ref, i+1), Ref: doc.Ref, Part: i + 1, Parts: len(parts),
				DocSHA256: hash, InputSHA256: digest([]byte(part.input)), Blocks: part.blocks,
			}
			if inputs[o.ID] != nil {
				return result, fmt.Errorf("task: duplicate order %s", o.ID)
			}
			inputs[o.ID] = []byte(part.input)
			result.Orders = append(result.Orders, o)
		}
	}
	return result, nil
}

func orderID(ref model.SourceRef, part int) string {
	key := ref.Source + "\x00" + ref.Path + "\x00" + strconv.Itoa(part)
	return digest([]byte(key))[:16]
}

func configPath(cfg *validate.Config, path string) string {
	path = filepath.FromSlash(strings.ReplaceAll(path, `\`, "/"))
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(cfg.BaseDir, path)
}

// Resolve existing ancestors before testing a possibly new work directory.
func canonical(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	suffix := ""
	for {
		real, err := filepath.EvalSymlinks(abs)
		if err == nil {
			return filepath.Join(real, suffix), nil
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(abs) == abs {
			return "", err
		}
		suffix = filepath.Join(filepath.Base(abs), suffix)
		abs = filepath.Dir(abs)
	}
}

func checkWork(cfg *validate.Config, work string) error {
	return checkDestination(cfg, work, []string{cfg.Output})
}

func checkDestination(cfg *validate.Config, work string, protected []string) error {
	dir, err := canonical(work)
	if err != nil {
		return err
	}
	for _, source := range cfg.Sources {
		protected = append(protected, source.Path)
	}
	for _, path := range protected {
		if path == "" {
			continue
		}
		root, err := canonical(configPath(cfg, path))
		if err != nil {
			return err
		}
		if info, err := os.Stat(root); err == nil {
			for cur := dir; ; cur = filepath.Dir(cur) {
				if ancestor, err := os.Stat(cur); err == nil && os.SameFile(info, ancestor) {
					return fmt.Errorf("task: %s inside protected path %s", work, root)
				}
				if filepath.Dir(cur) == cur {
					break
				}
			}
		}
		rel, err := filepath.Rel(strings.ToLower(root), strings.ToLower(dir))
		if err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return fmt.Errorf("task: %s inside protected path %s", work, root)
		}
	}
	return nil
}

func writeOrder(work string, o Order, input []byte) error {
	dir := filepath.Join(work, o.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("task: order directory must not be a symlink")
	}
	if err := writeFile(filepath.Join(dir, "order-1.md"), input); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, "order.json"), o)
}

func writeFile(path string, data []byte) error {
	return writeAtomic(filepath.Dir(path), path, data, os.Rename)
}

func writeAtomic(staging, path string, data []byte, publish func(string, string) error) (err error) {
	f, err := os.CreateTemp(staging, ".task-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	_, writeErr := f.Write(data)
	if err = errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return publish(f.Name(), path)
}
