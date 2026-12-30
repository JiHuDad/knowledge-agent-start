package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"kl/internal/mask"
	"kl/internal/model"
	"kl/internal/validate"
)

var ErrConfig = errors.New("task 설정 오류")

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

func readRegular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("task: expected regular file: %s", path)
	}
	return os.ReadFile(path)
}

func loadJSON(path string, dest any) error {
	data, err := readRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dest); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

type previous struct {
	order Order
	state State
}

// Include reservations even from orders outside the current document set.
func inventory(work string) (map[string]previous, error) {
	entries, err := os.ReadDir(work)
	if err != nil {
		return nil, err
	}
	old := make(map[string]previous)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		dir := filepath.Join(work, id)
		var p previous
		if err := loadJSON(filepath.Join(dir, "state.json"), &p.state); err != nil {
			return nil, err
		}
		// Older states used item_ids for both reservations and saved files.
		if len(p.state.Reservations) == 0 {
			for _, id := range p.state.ItemIDs {
				p.state.Reservations = append(p.state.Reservations, reservation{ID: id})
			}
		}
		if err := loadJSON(filepath.Join(dir, "order.json"), &p.order); err != nil {
			return nil, err
		}
		if p.order.ID != "" && p.order.ID != id {
			return nil, fmt.Errorf("task: order ID mismatch in %s", dir)
		}
		if p.state.Phase != "" || p.order.ID != "" || len(p.state.Reservations) > 0 {
			old[id] = p
		}
	}
	return old, nil
}

type sourcePath struct{ source, path string }

func key(ref model.SourceRef) sourcePath { return sourcePath{ref.Source, ref.Path} }

func sameInput(a, b Order) bool {
	return a.ID == b.ID && a.Ref == b.Ref && a.DocSHA256 == b.DocSHA256 &&
		a.InputSHA256 == b.InputSHA256 && a.Part == b.Part && a.Parts == b.Parts
}

// A saved part freezes the whole document, including parts that disappeared
// after a change in splitting. Keep intact saved states untouched on disk.
func changedDocuments(old map[string]previous, orders []Order) map[sourcePath]bool {
	current := make(map[string]Order)
	for _, o := range orders {
		current[o.ID] = o
	}
	frozen, changed := make(map[sourcePath]bool), make(map[sourcePath]bool)
	for id, p := range old {
		if p.order.ID == "" {
			continue
		}
		k := key(p.order.Ref)
		if len(p.state.Reservations) > 0 || p.state.Phase == "done" || p.state.Phase == "partial" {
			frozen[k] = true
		}
		if !sameInput(p.order, current[id]) {
			changed[k] = true
		}
	}
	for _, o := range orders {
		if old[o.ID].order.ID == "" {
			changed[key(o.Ref)] = true
		}
	}
	for k := range changed {
		if !frozen[k] {
			delete(changed, k)
		}
	}
	return changed
}

func (b *batch) record(id string, state State) error {
	if err := writeJSON(filepath.Join(b.work, id, "state.json"), state); err != nil {
		return err
	}
	b.summary.States[id] = state
	return nil
}

func archiveOrder(work, id string) error {
	archive, err := os.MkdirTemp(work, ".previous-")
	if err != nil {
		return err
	}
	return os.Rename(filepath.Join(work, id), filepath.Join(archive, id))
}

func (b *batch) external() bool { return b.cfg.Task.Scope != "internal" }

func (b *batch) requireMake() error {
	hint := "kl task make 실행 후 지시서를 다시 확인하세요"
	if b.external() {
		hint += ". 확인 후 --confirm-orders 옵션으로 실행하세요"
	}
	return fmt.Errorf("%w: %s 지시서가 없거나 원본 또는 지시서가 변경되었습니다. %s", ErrConfig, b.work, hint)
}

// Compare both files with the current plan, including the masked block list.
// Never trust a hash supplied by order.json alone.
func (b *batch) readOrder(o Order) ([]byte, error) {
	dir := filepath.Join(b.work, o.ID)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, b.requireMake()
	}
	want, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return nil, err
	}
	meta, err := readRegular(filepath.Join(dir, "order.json"))
	if err != nil || !bytes.Equal(meta, want) {
		return nil, b.requireMake()
	}
	data, err := readRegular(filepath.Join(dir, "order-1.md"))
	if err != nil || digest(data) != o.InputSHA256 {
		return nil, b.requireMake()
	}
	return data, nil
}

// Rebuild only unsaved orders. Move stale answers aside as a unit so even an
// interruption cannot pair an old result with new input bytes.
func (b *batch) prepare(old map[string]previous, makeOnly bool) error {
	s := &b.summary
	s.States = make(map[string]State)
	b.changed = changedDocuments(old, s.Orders)
	orders := s.Orders
	s.Orders = nil
	current := make(map[sourcePath]bool)
	for _, o := range orders {
		current[key(o.Ref)] = true
	}
	// A fully excluded document has a report-only state, never an empty
	// order. Part zero cannot collide with an executable part.
	for ref, doc := range b.prepared {
		k := key(ref)
		if doc.omitted && !current[k] && !b.changed[k] {
			current[k] = true
			s.States[orderID(ref, 0)] = State{Phase: "partial"}
		}
	}
	for _, p := range old {
		if p.order.ID == "" {
			continue
		}
		k := key(p.order.Ref)
		// Even an old frozen order must not reintroduce a secret file name
		// into the current report. Inventory still reserves its IDs.
		if mask.SecretLabel(baseName(p.order.Ref)) {
			delete(b.changed, k)
			continue
		}
		if b.changed[k] {
			p.state.Phase = "changed"
			// A frozen order may predate the current omission policy.
			p.order.Blocks = nil
			p.state.UnusedBlocks = nil
			s.States[p.order.ID] = p.state
			s.Orders = append(s.Orders, p.order)
		} else if current[k] && b.inputs[p.order.ID] == nil {
			if !makeOnly {
				return b.requireMake()
			}
			// A shorter document can lose entire unsaved parts.
			if err := archiveOrder(b.work, p.order.ID); err != nil {
				return err
			}
		}
	}
	slices.SortFunc(s.Orders, func(a, b Order) int { return strings.Compare(a.ID, b.ID) })
	if !makeOnly && b.runner != nil && len(orders) == 0 && len(s.States) == 0 {
		return b.requireMake()
	}
	for _, o := range orders {
		if b.changed[key(o.Ref)] {
			continue
		}
		s.Orders = append(s.Orders, o)
		p := old[o.ID]
		if !makeOnly {
			data, err := b.readOrder(o)
			if err != nil {
				return err
			}
			// Use only the bytes actually reviewed on disk. plan supplies the
			// expected hash for the current document, template and config.
			b.inputs[o.ID] = data
			if p.state.Phase == "" {
				p.state.Phase = "ready"
			}
			s.States[o.ID] = p.state
			continue
		}
		dir := filepath.Join(b.work, o.ID)
		if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
			return fmt.Errorf("task: unsafe order directory %s", dir)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		input := b.inputs[o.ID]
		if sameInput(p.order, o) {
			if _, err := b.readOrder(o); err != nil {
				if err := writeOrder(b.work, o, input); err != nil {
					return err
				}
			}
			if p.state.Phase != "" {
				s.States[o.ID] = p.state
				continue
			}
		} else {
			if p.order.ID != "" || p.state.Phase != "" {
				if len(p.state.Reservations) > 0 {
					return fmt.Errorf("task: missing metadata for reserved IDs in %s", dir)
				}
				if err := archiveOrder(b.work, o.ID); err != nil {
					return err
				}
			} else if _, err := os.Lstat(filepath.Join(dir, "result-1.txt")); err == nil {
				return fmt.Errorf("task: answer without order metadata in %s", dir)
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := writeOrder(b.work, o, input); err != nil {
				return err
			}
		}
		if err := b.record(o.ID, State{Phase: "ready"}); err != nil {
			return err
		}
	}
	return nil
}

func openWorkspace(cfg *validate.Config, work string) (*os.File, error) {
	if cfg == nil || work == "" || cfg.Output == "" {
		return nil, fmt.Errorf("%w: config, output and work directory required", ErrConfig)
	}
	if err := checkWork(cfg, work); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return mkdirLock(work)
}

func mkdirLock(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := lockDir(dir)
	if err != nil {
		return nil, fmt.Errorf("task: 폴더 잠금 실패 %s: %w", dir, err)
	}
	return f, nil
}
