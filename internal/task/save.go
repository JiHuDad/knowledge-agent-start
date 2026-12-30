package task

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"kl/internal/model"
	"kl/internal/validate"
)

type sequence struct {
	pattern *regexp.Regexp
	last    int
	dir     string
}

// Match the number slot, not digits in the feature, kind or literal suffix.
func numberPattern(template string) (*regexp.Regexp, error) {
	if template == "" {
		template = "{kind}-{feature}-{num:03}"
	}
	var pattern strings.Builder
	pattern.WriteString("^")
	start := 0
	for _, pair := range idSlot.FindAllStringIndex(template, -1) {
		pattern.WriteString(regexp.QuoteMeta(template[start:pair[0]]))
		slot := template[pair[0]:pair[1]]
		switch slot {
		case "{kind}", "{feature}":
			pattern.WriteString(".+?")
		case "{num}":
			pattern.WriteString("([0-9]+)")
		default:
			width, err := strconv.Atoi(slot[5 : len(slot)-1])
			if err != nil || width < 1 || width > 1000 {
				return nil, errors.New("invalid number width")
			}
			fmt.Fprintf(&pattern, "([0-9]{%d})", width)
		}
		start = pair[1]
	}
	pattern.WriteString(regexp.QuoteMeta(template[start:]) + "$")
	re, err := regexp.Compile(pattern.String())
	if err != nil || re.NumSubexp() == 0 {
		return nil, errors.New("ids requires a number slot")
	}
	return re, nil
}

func (s sequence) number(id string) (int, error) {
	match := s.pattern.FindStringSubmatch(id)
	if match == nil {
		return 0, nil
	}
	return strconv.Atoi(match[1])
}

func newSequence(cfg *validate.Config, output string, old map[string]previous) (sequence, error) {
	re, err := numberPattern(cfg.IDs)
	if err != nil {
		return sequence{}, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	s := sequence{pattern: re, dir: filepath.Join(output, "candidates")}
	include := func(id string) error {
		n, err := s.number(id)
		s.last = max(s.last, n)
		return err
	}
	for _, p := range old {
		for _, r := range p.state.Reservations {
			if err := include(r.ID); err != nil {
				return s, err
			}
		}
	}
	err = filepath.WalkDir(output, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: output symlink %s", ErrConfig, path)
		}
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(path), ".md") {
			return include(strings.TrimSuffix(entry.Name(), filepath.Ext(path)))
		}
		return nil
	})
	return s, err
}

// A hard link publishes a complete temporary file atomically without replacing
// a file that appeared after allocation. Only a replay may find identical bytes.
func publishCandidate(staging, path string, data []byte, replay bool) error {
	if replay {
		existing, err := readRegular(path)
		if err == nil {
			if bytes.Equal(existing, data) {
				return nil
			}
			return fmt.Errorf("candidate conflict: %s", path)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// Keep interrupted temporary files out of the tree scanned by validate.
	// A separate output volume needs its own same-filesystem staging file.
	publish := func(tmp, dest string) error {
		if err := os.Link(tmp, dest); err != nil {
			return err
		}
		return os.Remove(tmp)
	}
	err := writeAtomic(staging, path, data, publish)
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) && !errors.Is(err, os.ErrExist) {
		return writeAtomic(filepath.Dir(path), path, data, publish)
	}
	return err
}

// Save only this attempt's new candidates. A replay reuses its exact slice
// of reservations. Previously published attempts are never written again.
func (b *batch) save(o Order, doc model.Document, st *State, drafts []Draft, previous State) error {
	start := len(st.Reservations)
	replay := st.Attempts <= previous.Attempts
	recovering := previous.Phase == "saving" && st.Attempts == previous.Attempts
	var files [][]byte
	for i, d := range drafts {
		n := b.numbers.last + 1
		reserved := replay && start+i < len(previous.Reservations)
		if reserved {
			var err error
			n, err = b.numbers.number(previous.Reservations[start+i].ID)
			if err != nil || n <= 0 {
				return errors.New("invalid reserved ID")
			}
		}
		id, data, err := d.candidate(b.cfg, doc, n)
		if reserved {
			r := previous.Reservations[start+i]
			if err != nil || id != r.ID || (r.SHA256 != "" && r.SHA256 != digest(data)) {
				return fmt.Errorf("reserved candidate mismatch: %s", r.ID)
			}
		} else {
			if b.numbers.last == math.MaxInt {
				err = errors.New("candidate number overflow")
			}
			// A saving attempt may have reserved only a prefix before
			// exhausting the ID range. Reproduce the error, never add IDs.
			if replay && (!recovering || i == 0 || err == nil) {
				return errors.New("cannot reconstruct reserved candidates")
			}
			if err != nil {
				st.Issues = append(st.Issues, issue(o, "save", err.Error()))
				for _, remaining := range drafts[i:] {
					number := remaining.number
					if number == 0 {
						number = len(st.Rejected) + 1
					}
					st.Rejected = append(st.Rejected, RejectedItem{
						Number: number, Index: remaining.index, Title: remaining.Title,
						Kind: remaining.Kind, Feature: remaining.Feature, Reason: err.Error(),
					})
				}
				break
			}
			b.numbers.last = n
		}
		st.Reservations = append(st.Reservations, reservation{id, digest(data)})
		files = append(files, data)
	}
	if st.Attempts == previous.Attempts && len(st.Reservations) != len(previous.Reservations) {
		return errors.New("reserved candidate count mismatch")
	}
	if len(files) == 0 {
		return nil
	}
	if !replay || recovering {
		st.Phase = "saving"
		if err := b.record(o.ID, *st); err != nil {
			return err
		}
		if err := os.MkdirAll(b.numbers.dir, 0700); err != nil {
			return err
		}
		info, err := os.Lstat(b.numbers.dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("unsafe candidate directory %s", b.numbers.dir)
		}
	}
	for i, data := range files {
		r := st.Reservations[start+i]
		if !replay || recovering {
			path := filepath.Join(b.numbers.dir, r.ID+".md")
			if err := publishCandidate(b.work, path, data, recovering); err != nil {
				return err
			}
		}
		if reason := r.problem(b.numbers.dir); reason != "" {
			return fmt.Errorf("%s: %s", r.ID, reason)
		}
		st.ItemIDs = append(st.ItemIDs, r.ID)
		for _, ev := range drafts[i].Evidence {
			st.UsedLocs = append(st.UsedLocs, ev.Loc)
		}
	}
	return nil
}

// Pre-digest states can be upgraded only from the checked answer and the
// unchanged document. Never trust the current candidate as its own baseline.
func (b *batch) recoverDigests(o Order, st *State, docs []model.Document) {
	data, err := readRegular(filepath.Join(b.work, o.ID, fmt.Sprintf("result-%d.txt", st.Attempts)))
	if err != nil || digest(data) != st.ResultSHA256 {
		return
	}
	pattern, err := numberPattern(b.cfg.IDs)
	if err != nil {
		return
	}
	seq := sequence{pattern: pattern}
	for _, doc := range docs {
		if doc.Ref != o.Ref {
			continue
		}
		drafts, _, _, _ := Check(o, doc, b.cfg, data)
		for i, r := range st.Reservations {
			if r.SHA256 != "" {
				continue
			}
			n, err := seq.number(r.ID)
			if err != nil || n <= 0 || i >= len(drafts) {
				continue
			}
			id, content, err := drafts[i].candidate(b.cfg, doc, n)
			if err == nil && id == r.ID {
				st.Reservations[i].SHA256 = digest(content)
			}
		}
		return
	}
}
