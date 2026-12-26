package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/puffball1567/koichiro/internal/engine"
)

// Baseline is a comparison of a run with a record of known findings. A nil Baseline is that of a
// run compared with none.
type Baseline struct {
	Path         string
	Fresh, Known int // findings not in the record, and in it
	Gone         int // findings of the record that no longer occur in the files analysed
	knownIn      map[*engine.File][]bool
}

// isKnown reports whether finding i of a file is in the record.
func (b *Baseline) isKnown(f *engine.File, i int) bool { return b != nil && b.knownIn[f][i] }

// WriteBaseline records the findings of a run in a file and returns their number.
func WriteBaseline(path string, run *engine.Run) (int, error) {
	counts := map[key]int{}
	total := 0
	for _, f := range run.Files {
		if f.Err != nil {
			continue
		}
		for _, d := range f.Findings {
			if d.Severity != engine.Advisory {
				counts[keyOf(f, d)]++
				total++
			}
		}
	}
	keys := make([]key, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y key) int { return strings.Compare(x.String(), y.String()) })
	text := pretty(object{{"version", 1}, {"tool", "koichiro"}, {"kind", "baseline"},
		{"koichiroVersion", Version},
		{"findings", array(keys, func(k key) any {
			return object{{"file", k.file}, {"code", k.code}, {"message", k.message}, {"count", counts[k]}}
		})}})
	return total, os.WriteFile(path, []byte(text+"\n"), 0o666)
}

func readBaseline(path string) (map[key]int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var record struct {
		Kind     string
		Findings *[]struct {
			File, Code, Message *string
			Count               *int
		}
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, err
	}
	if record.Kind != "baseline" {
		return nil, errors.New("not a koichiro baseline")
	}
	if record.Findings == nil {
		return nil, errors.New("it has no 'findings'")
	}
	counts := map[key]int{}
	for i, e := range *record.Findings {
		if e.File == nil || e.Code == nil || e.Message == nil || e.Count == nil {
			return nil, fmt.Errorf("findings[%d] needs 'file', 'code', 'message' and 'count'", i)
		}
		counts[key{*e.File, *e.Code, *e.Message}] = *e.Count
	}
	return counts, nil
}

// ReadBaseline compares a run with the record in a file. A finding that occurs more often than
// recorded is new from there on.
func ReadBaseline(path string, run *engine.Run) (*Baseline, error) {
	remaining, err := readBaseline(path)
	if err != nil {
		return nil, err
	}
	b := &Baseline{Path: path, knownIn: map[*engine.File][]bool{}}
	analysed := map[string]bool{}
	for _, f := range run.Files {
		if f.Err != nil {
			continue
		}
		for _, source := range f.Sources() {
			analysed[displayPath(source)] = true
		}
		known := make([]bool, len(f.Findings))
		for i, d := range f.Findings {
			if d.Severity == engine.Advisory {
				continue
			}
			if k := keyOf(f, d); remaining[k] > 0 {
				remaining[k]--
				known[i] = true
				b.Known++
			} else {
				b.Fresh++
			}
		}
		b.knownIn[f] = known
	}
	for k, n := range remaining {
		if analysed[k.file] {
			b.Gone += n
		}
	}
	return b, nil
}

// Issues returns the number of findings that decide the result of a run.
func Issues(run *engine.Run, base *Baseline) int {
	n := 0
	for _, f := range run.Files {
		for i, d := range f.Findings {
			if d.Severity != engine.Advisory && !base.isKnown(f, i) {
				n++
			}
		}
	}
	return n
}
