package safety

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// currentDigest returns the digest of a file, or "" if it cannot be read.
func currentDigest(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return digest(data)
}

func (l *loader) timingDocument(path string) {
	doc := l.read(path, "timing")
	doc.keys(path, "schemaVersion", "kind", "id", "version", "assumption", "artifact", "sources",
		"functions")
	doc.word("version", path)
	assumption := doc.word("assumption", path)
	n := doc.get("artifact")
	if n == nil {
		fail(path, ": timing requires 'artifact' (the analyzed binary and its sha1)")
	}
	n.keys(path+": artifact", "path", "sha1")
	binary := beside(path, n.word("path", path+": artifact"))
	want := strings.ToUpper(n.word("sha1", path+": artifact"))
	stale := ""
	if found := currentDigest(binary); found == "" {
		stale = "the analyzed binary " + binary + " is not available"
	} else {
		l.inputs = append(l.inputs, input{binary, found})
		if found != want {
			stale = "the analyzed binary " + binary + " has changed"
		}
	}
	var sources []string
	for _, n := range doc.list("sources", path+": sources must be a nonempty array") {
		where := path + ": source"
		n.keys(where, "path", "sha1")
		source := beside(path, n.word("path", where))
		sources = append(sources, source)
		if stale == "" && currentDigest(source) != strings.ToUpper(n.word("sha1", where)) {
			stale = "the bound was produced from a different version of " + source
		}
	}
	for _, n := range doc.list("functions", path+": functions must be a nonempty array") {
		where := path + ": timing function"
		n.keys(where, "source", "name", "value", "unit", "method", "tool")
		source := beside(path, n.word("source", where))
		if !slices.Contains(sources, source) {
			fail(path, ": timing function source ", source, " is not among the bound sources")
		}
		name := n.word("name", where)
		if !n.get("value").within(0, 1<<63-1) {
			fail(path, ": timing value must be a nonnegative integer")
		}
		b := timingBound{value: n.get("value").number, unit: n.word("unit", where),
			method: n.word("method", where), tool: n.word("tool", where),
			origin: path, assumption: assumption, stale: stale}
		if b.unit != "cycles" && b.unit != "ns" {
			fail(path, ": timing unit must be cycles or ns")
		}
		if b.method != "static-analysis" && b.method != "measurement" {
			fail(path, ": timing method must be static-analysis or measurement")
		}
		key := timingKey{source, name}
		l.timingBounds[key] = append(l.timingBounds[key], b)
	}
}

func (l *loader) stackDocument(path string) {
	doc := l.read(path, "stackUsage")
	doc.keys(path, "schemaVersion", "kind", "id", "version", "assumption", "perCallBytes", "reports")
	doc.word("version", path)
	frame := stackFrame{assumption: doc.word("assumption", path)}
	if !doc.get("perCallBytes").within(0, 4096) {
		fail(path, ": perCallBytes must be an integer from 0 to 4096 ",
			"(stack a call adds beyond the reported frames)")
	}
	frame.perCallBytes = doc.get("perCallBytes").number
	for _, n := range doc.list("reports", path+": reports must be a nonempty array") {
		where := path + ": report"
		n.keys(where, "path", "format", "source", "sourceSha1")
		frame.report = beside(path, n.word("path", where))
		source := beside(path, n.word("source", where))
		format := n.word("format", where)
		if format != "gcc" && format != "clang" {
			fail(path, ": report format must be gcc (file:line:column:name) or clang (file:line:name)")
		}
		recorded := strings.ToUpper(n.word("sourceSha1", where))
		text := readFile(frame.report)
		l.inputs = append(l.inputs, input{frame.report, digest(text)})
		if currentDigest(source) != recorded {
			l.staleStackSources[source] = frame.report
		}
		l.stackReport(string(text), source, format, frame)
	}
}

// stackReport reads what a compiler writes with -fstack-usage.
func (l *loader) stackReport(text, source, format string, frame stackFrame) {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n")
	for i, line := range lines {
		if blank(line) {
			continue
		}
		where := frame.report + ":" + strconv.Itoa(i+1)
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			fail(where, ": expected location, bytes and qualifier separated by tabs")
		}
		location := strings.Split(fields[0], ":")
		parts := 3
		if format == "gcc" {
			parts = 4
		}
		if len(location) < parts {
			fail(where, ": location does not have the ", format, " form")
		}
		name := location[len(location)-1]
		rest := len(location) - (parts - 1)
		at, err := strconv.Atoi(location[rest])
		if err != nil {
			fail(where, ": invalid line number")
		}
		if format == "gcc" {
			if _, err := strconv.Atoi(location[rest+1]); err != nil {
				fail(where, ": invalid column number")
			}
		}
		file := strings.Join(location[:rest], ":")
		if file[strings.LastIndexByte(file, '/')+1:] != filepath.Base(source) {
			fail(where, ": entry for '", file, "' in the report of ", source)
		}
		frame.bytes, err = strconv.ParseInt(strings.Trim(fields[1], space), 10, 64)
		if err != nil {
			fail(where, ": invalid byte count")
		}
		if frame.bytes < 0 {
			fail(where, ": negative byte count")
		}
		switch qualifier := strings.Trim(fields[2], space); qualifier {
		case "static", "dynamic,bounded":
			frame.bounded = true
		case "dynamic":
			frame.bounded = false
		default:
			fail(where, ": unknown qualifier '", qualifier, "'")
		}
		key := stackKey{source, at, name}
		if _, ok := l.stackFrames[key]; ok {
			fail(where, ": repeats an entry for ", name, " at line ", at)
		}
		l.stackFrames[key] = frame
	}
}
