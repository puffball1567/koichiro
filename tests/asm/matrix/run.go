package matrix

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Finding is one of koichiro's; Line counts from the first line of the function.
type Finding struct {
	Line          int
	Code, Message string
}

// Outcome is what was seen of a cell.
type Outcome struct {
	Findings []Finding
	// The same from the other reports, and with other functions around it.
	Text, Sarif, Moved []Finding
	ExitWrong          string // the exit status contradicts the findings of the file
	Overclaims         string // the coverage says that nothing is left unchecked where something was refused
	Assembles          string // what clang says against it
	Native             []string
	NativeWhy          string // why it was not run
}

// Refused: nothing but that koichiro does not follow the statement.
func (o *Outcome) Refused() bool {
	return len(o.Findings) > 0 && !slices.ContainsFunc(o.Findings, func(f Finding) bool { return f.Code != "UNSUPPORTED_CONSTRUCT" })
}

// Partly: the statement is not followed, whatever else is reported.
func (o *Outcome) Partly() bool {
	return slices.ContainsFunc(o.Findings, func(f Finding) bool { return f.Code == "UNSUPPORTED_CONSTRUCT" })
}

func (o *Outcome) Clean() bool { return len(o.Findings) == 0 }

// Tools are the programs that judge.
type Tools struct {
	Koichiro string
	Clang    string // empty: there is none
	Dir      string // for files
	Jobs     int
}

const perFile = 250

type placed struct {
	number int // in the list of cells
	cell   Cell
	source Source
	first  int // line, from 1
}

type file struct {
	name  string
	key   Cell // the dimensions that a file has as a whole
	cells []placed
	text  string
}

func fileKey(c Cell) Cell {
	return Cell{Target: c.Target, Dialect: c.Dialect, Pic: c.Pic, Lang: c.Lang, Spell: map[bool]Spell{true: PlainC, false: Plain}[c.Spell == PlainC]}
}

// arrange puts the cells into files; those that need the same options go together.
func arrange(dir string, cells []Cell) (files []*file) {
	open := map[Cell]*file{}
	for i, c := range cells {
		k := fileKey(c)
		f := open[k]
		if f == nil {
			suffix := map[Lang]string{C: ".c", CXX: ".cpp"}[c.Lang]
			f = &file{name: filepath.Join(dir, fmt.Sprintf("m%d%s", len(files), suffix)), key: k}
			files = append(files, f)
			open[k] = f
		}
		f.cells = append(f.cells, placed{number: i, cell: c, source: Function(c, strconv.Itoa(i))})
		if len(f.cells) == perFile {
			delete(open, k)
		}
	}
	return files
}

const neighbour = "void harmless%d(char *a) { if (a) a[0] = 0; }\n"

// write puts the functions one after the other, or in the opposite order with others in between.
func (f *file) write(moved bool) error {
	var b strings.Builder
	b.WriteString(Head)
	if f.key.Spell == PlainC {
		b.WriteString(PlainHead)
	}
	if moved {
		slices.Reverse(f.cells)
	}
	for i := range f.cells {
		if moved {
			fmt.Fprintf(&b, neighbour, i)
		}
		b.WriteString(Between)
		f.cells[i].first = strings.Count(b.String(), "\n") + 1
		b.WriteString(f.cells[i].source.Text)
	}
	b.WriteString(Foot)
	f.text = b.String()
	return os.WriteFile(f.name, []byte(f.text), 0o644)
}

var triples = [...]string{"x86_64-unknown-linux-gnu", "aarch64-unknown-linux-gnu", "x86_64-apple-macos13", "arm64-apple-macos13",
	"x86_64-pc-windows-msvc", "aarch64-pc-windows-msvc"}

func (f *file) options() []string {
	args := []string{"-target", triples[f.key.Target], "-ffreestanding"}
	switch f.key.Dialect {
	case Intel:
		args = append(args, "-masm=intel")
	case MS:
		args = append(args, "-fasm-blocks")
	}
	if f.key.Pic == WithPic && !f.key.windows() {
		args = append(args, "-fPIC")
	}
	if f.key.Lang == C {
		return append(args, "-std=gnu11")
	}
	return append(args, "-std=gnu++14", "-fno-exceptions")
}

// owner gives the function that a line belongs to.
func (f *file) owner(line int) (*placed, int) {
	for i := range f.cells {
		p := &f.cells[i]
		if rel := line - p.first; rel >= 0 && rel < strings.Count(p.source.Text, "\n") {
			return p, rel
		}
	}
	return nil, 0
}

type report struct {
	Findings []struct {
		Line           int
		Code, Severity string
		Message        string
	}
	Coverage struct{ Functions, NothingLeftUnchecked int }
}

// koichiro runs it in one format and gives what it printed and its exit status.
func (t *Tools) koichiro(f *file, format string) (string, int, error) {
	args := append([]string{"--format=" + format, "--compile-commands=" + os.DevNull, filepath.Base(f.name), "--"}, f.options()...)
	cmd := exec.Command(t.Koichiro, args...)
	cmd.Dir = filepath.Dir(f.name)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return "", 0, err
	}
	if status := cmd.ProcessState.ExitCode(); status == 0 || status == 1 {
		return out.String(), status, nil
	}
	return "", 0, fmt.Errorf("%s: koichiro %s: %s%.600s", filepath.Base(f.name), strings.Join(args, " "), errOut.String(), out.String())
}

// find gives each function its findings. One that belongs to none is an error.
func (f *file) find(all []Finding, put func(number int, found Finding)) error {
	for _, x := range all {
		p, rel := f.owner(x.Line)
		if p == nil {
			return fmt.Errorf("%s:%d: a finding outside of all functions: %s %s", filepath.Base(f.name), x.Line, x.Code, x.Message)
		}
		x.Line = rel
		put(p.number, x)
	}
	return nil
}

func parseJSON(text string) (all []Finding, r report, err error) {
	if err = json.Unmarshal([]byte(text), &r); err != nil {
		return nil, r, err
	}
	for _, x := range r.Findings {
		if x.Severity == "error" || x.Severity == "warning" {
			all = append(all, Finding{x.Line, x.Code, x.Message})
		}
	}
	return all, r, nil
}

var textFinding = regexp.MustCompile(`(?m)^m\d+\.c(?:pp)?:(\d+): (?:error|warning): (.*) \[([A-Z_]+)\]$`)

func parseText(text string) (all []Finding) {
	for _, m := range textFinding.FindAllStringSubmatch(text, -1) {
		line, _ := strconv.Atoi(m[1])
		all = append(all, Finding{line, m[3], m[2]})
	}
	return all
}

func parseSarif(text string) (all []Finding, err error) {
	var s struct {
		Runs []struct {
			Results []struct {
				RuleID, Level string
				Message       struct{ Text string }
				Locations     []struct {
					PhysicalLocation struct{ Region struct{ StartLine int } }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		return nil, err
	}
	for _, r := range s.Runs {
		for _, x := range r.Results {
			if (x.Level == "error" || x.Level == "warning") && len(x.Locations) > 0 {
				all = append(all, Finding{x.Locations[0].PhysicalLocation.Region.StartLine, x.RuleID, x.Message.Text})
			}
		}
	}
	return all, nil
}

// Judge runs koichiro and the compiler on all cells. around: also the other reports and other
// functions around each; cells written as plain C have no use for that.
func (t *Tools) Judge(cells []Cell, around bool) ([]Outcome, error) {
	dir, err := os.MkdirTemp(t.Dir, "cells")
	if err != nil {
		return nil, err
	}
	outcomes := make([]Outcome, len(cells))
	files := arrange(dir, cells)
	errs := make([]error, len(files))
	var wait sync.WaitGroup
	slots := make(chan struct{}, t.Jobs)
	for i, f := range files {
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			errs[i] = t.judge(f, outcomes, around && f.key.Spell != PlainC)
		}()
	}
	wait.Wait()
	return outcomes, errors.Join(errs...)
}

func (t *Tools) judge(f *file, outcomes []Outcome, around bool) error {
	if err := f.write(false); err != nil {
		return err
	}
	text, status, err := t.koichiro(f, "json")
	if err != nil {
		return err
	}
	all, r, err := parseJSON(text)
	if err != nil {
		return err
	}
	if err := f.find(all, func(n int, x Finding) { outcomes[n].Findings = append(outcomes[n].Findings, x) }); err != nil {
		return err
	}
	if err := t.assemble(f, outcomes); err != nil {
		return err
	}
	if !around {
		return nil
	}

	wrong := ""
	if (status == 1) != (len(all) > 0) {
		wrong = fmt.Sprintf("exit status %d with %d findings", status, len(all))
	}
	refused, claims := 0, ""
	for _, p := range f.cells {
		if p.cell.Place != FileScope && slices.ContainsFunc(outcomes[p.number].Findings, func(x Finding) bool { return x.Code == "UNSUPPORTED_CONSTRUCT" }) {
			refused++
		}
	}
	if left := r.Coverage.Functions - r.Coverage.NothingLeftUnchecked; left < refused {
		claims = fmt.Sprintf("%d functions with something refused, but only %d with something unchecked", refused, left)
	}
	for _, p := range f.cells {
		outcomes[p.number].ExitWrong, outcomes[p.number].Overclaims = wrong, claims
	}
	if text, _, err = t.koichiro(f, "text"); err != nil {
		return err
	}
	if err := f.find(parseText(text), func(n int, x Finding) { outcomes[n].Text = append(outcomes[n].Text, x) }); err != nil {
		return err
	}
	if text, _, err = t.koichiro(f, "sarif"); err != nil {
		return err
	}
	if all, err = parseSarif(text); err != nil {
		return err
	}
	if err := f.find(all, func(n int, x Finding) { outcomes[n].Sarif = append(outcomes[n].Sarif, x) }); err != nil {
		return err
	}
	if err := f.write(true); err != nil {
		return err
	}
	if text, _, err = t.koichiro(f, "json"); err != nil {
		return err
	}
	if all, _, err = parseJSON(text); err != nil {
		return err
	}
	return f.find(all, func(n int, x Finding) { outcomes[n].Moved = append(outcomes[n].Moved, x) })
}

var clangError = regexp.MustCompile(`(?m)^(?:.*[/\\])?m\d+\.c(?:pp)?:(\d+):\d+: error: (.*)$`)

// assemble has clang compile a file for its target: what it does not accept is no case for koichiro.
func (t *Tools) assemble(f *file, outcomes []Outcome) error {
	if t.Clang == "" {
		return nil
	}
	args := append(f.options(), "-w", "-ferror-limit=0", "-c", filepath.Base(f.name), "-o", filepath.Base(f.name)+".o")
	cmd := exec.Command(t.Clang, args...)
	cmd.Dir = filepath.Dir(f.name)
	out, err := cmd.CombinedOutput()
	os.Remove(f.name + ".o")
	if err == nil {
		return nil
	}
	found := false
	for _, m := range clangError.FindAllStringSubmatch(string(out), -1) {
		line, _ := strconv.Atoi(m[1])
		if p, _ := f.owner(line); p != nil {
			outcomes[p.number].Assembles = m[2]
			found = true
		}
	}
	if !found {
		return fmt.Errorf("clang %s: %v\n%.1500s", strings.Join(args, " "), err, out)
	}
	return nil
}

// ---- execution

// CanRun says whether the functions of a target run here.
func CanRun(t Target) bool {
	return t == LinuxX86 && runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
}

// lacking begins the result where the processor does not have an instruction: SIGILL.
const lacking = "signal 4 "

// Execute runs cells in processes of their own, with memory that faults around each object and after
// its release. The results of the ways to run one are in Native: ok, or what went wrong.
func (t *Tools) Execute(cells []Cell, outcomes []Outcome) error {
	var some []Cell
	var number []int
	for i, c := range cells {
		if CanRun(c.Target) && c.Spell != PlainC && outcomes[i].Assembles == "" {
			some, number = append(some, c), append(number, i)
		}
	}
	if len(some) == 0 {
		return nil
	}
	if t.Clang == "" {
		return errors.New("there is no clang")
	}
	dir, err := os.MkdirTemp(t.Dir, "native")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "guard.c"), []byte(guardSource), 0o644); err != nil {
		return err
	}
	files := arrange(dir, some)
	errs := make([]error, len(files))
	var wait sync.WaitGroup
	slots := make(chan struct{}, t.Jobs)
	for i, f := range files {
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			errs[i] = t.execute(f, func(n int, s string) { outcomes[number[n]].Native = append(outcomes[number[n]].Native, s) })
		}()
	}
	wait.Wait()
	return errors.Join(errs...)
}

func (t *Tools) execute(f *file, put func(int, string)) error {
	if err := f.write(false); err != nil {
		return err
	}
	var table strings.Builder
	for _, p := range f.cells {
		fmt.Fprintf(&table, "void f%d(int, char *);\n", p.number)
	}
	table.WriteString("const struct entry entries[] = {\n")
	for _, p := range f.cells {
		fmt.Fprintf(&table, "  {%d, %d, f%d},\n", p.number, map[bool]int{true: 1, false: 0}[p.cell.State == Borrowed], p.number)
	}
	table.WriteString("  {-1, 0, 0}};\n")
	base := strings.TrimSuffix(f.name, filepath.Ext(f.name))
	runner := base + "-run.c"
	if err := os.WriteFile(runner, []byte("struct entry { int number, borrowed; void (*f)(int, char *); };\n"+table.String()), 0o644); err != nil {
		return err
	}
	clang := func(args ...string) error {
		cmd := exec.Command(t.Clang, args...)
		cmd.Dir = filepath.Dir(f.name)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("clang %s: %v\n%.1500s", strings.Join(args, " "), err, out)
		}
		return nil
	}
	if err := clang(append(f.options(), "-w", "-O1", "-fno-builtin", "-c", f.name, "-o", base+".o")...); err != nil {
		return err
	}
	program := base + ".exe"
	if err := clang("-w", "-O1", "-fno-builtin", base+".o", runner, "guard.c", "-o", program); err != nil {
		return err
	}
	run := exec.Command(program)
	if limit, err := exec.LookPath("prlimit"); err == nil { // no core dump, should it die by a signal
		run = exec.Command(limit, "--core=1:1", program)
	}
	out, err := run.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("%s: %w: %s", filepath.Base(program), err, exit.Stderr)
		}
		return fmt.Errorf("%s: %w", filepath.Base(program), err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		name, result, ok := strings.Cut(line, " ")
		n, err := strconv.Atoi(name)
		if !ok || err != nil {
			return fmt.Errorf("%s: unexpected output %q", program, line)
		}
		put(n, result)
	}
	return nil
}

const guardSource = `
#define _GNU_SOURCE
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/wait.h>
#include <unistd.h>

struct entry { int number, borrowed; void (*f)(int, char *); };
extern const struct entry entries[];

char *keep;
volatile char sink;

// Every object is alone in a page between two that may not be touched, at the end of its page or at
// the beginning. The rest of the page has a pattern, and the page is closed by the release.
static struct object { char *page, *start; size_t size; int live, ours; } objects[1 << 16];
static int count, low, ours;

static void stop(int status) { _exit(status); }

void *malloc(size_t n) {
  size_t room = (n + 4095) / 4096 * 4096;
  if (!n) room = 4096;
  char *page = mmap(0, room + 8192, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
  if (page == MAP_FAILED || count == 1 << 16) return 0;
  page += 4096;
  mprotect(page, room, PROT_READ | PROT_WRITE);
  char *start = low ? page : page + room - (n + 15) / 16 * 16;
  memset(page, 0x5a, room);
  objects[count++] = (struct object){page, start, n, 1, ours};
  return start;
}

static void whole(struct object *o) {
  size_t room = (o->size + 4095) / 4096 * 4096;
  for (char *p = o->page; p < o->page + room; p++)
    if ((p < o->start || p >= o->start + o->size) && *p != 0x5a) stop(44);
}

void free(void *p) {
  if (!p) return;
  for (int i = count; i-- > 0;)
    if (objects[i].start == p && objects[i].live) {
      if (objects[i].size) whole(&objects[i]);
      objects[i].live = 0;
      mprotect(objects[i].page, (objects[i].size + 4095) / 4096 * 4096, PROT_NONE);
      return;
    }
  stop(42);
}

void *calloc(size_t a, size_t b) { void *p = malloc(a * b); if (p) memset(p, 0, a * b); return p; }
void *realloc(void *p, size_t n) {
  void *q = malloc(n);
  if (p && q) {
    for (int i = 0; i < count; i++)
      if (objects[i].start == p) memcpy(q, p, objects[i].size < n ? objects[i].size : n);
    free(p);
  }
  return q;
}

void borrow(char *p) { sink = p[0]; }
void take(char *p) { free(p); }
void stranger(char *p) { free(p); }
char *maybe(void) { return 0; }

// Faults are what bad cases are expected to end with. They are caught, on a stack of their own, and
// leave with an exit status, so that the system does not see a crash.
static struct fault { int signal; char *address; } *fault; // shared with the parent
enum { FAULT = 45 };
static char stack[1 << 16];

static void caught(int number, siginfo_t *info, void *context) {
  (void)context;
  fault->signal = number;
  fault->address = info->si_addr;
  _exit(FAULT);
}

static void catch_faults(void) {
  static const int numbers[] = {SIGSEGV, SIGBUS, SIGILL, SIGFPE, SIGABRT, SIGTRAP, SIGSYS, SIGALRM};
  stack_t other = {.ss_sp = stack, .ss_size = sizeof stack};
  struct sigaction action;
  memset(&action, 0, sizeof action);
  action.sa_sigaction = caught;
  action.sa_flags = SA_SIGINFO | SA_ONSTACK;
  if (sigaltstack(&other, 0)) stop(46);
  for (size_t i = 0; i < sizeof numbers / sizeof *numbers; i++)
    if (sigaction(numbers[i], &action, 0)) stop(46);
}

static void one(const struct entry *e, int n) {
  alarm(5);
  char *given = 0;
  if (e->borrowed) memset(given = malloc(64), 1, 64);
  ours = 1;
  e->f(n, given);
  ours = 0;
  for (int i = 0; i < count; i++)
    if (objects[i].live && objects[i].ours) stop(43);
  if (given) free(given);
  for (int i = 0; i < count; i++)
    if (objects[i].live && objects[i].start != given && objects[i].size) whole(&objects[i]);
  stop(0);
}

int main(void) {
  static char lines[1 << 16];
  fault = mmap(0, 4096, PROT_READ | PROT_WRITE, MAP_SHARED | MAP_ANONYMOUS, -1, 0);
  if (fault == MAP_FAILED) return 1;
  catch_faults(); // the children inherit it
  setvbuf(stdout, lines, _IOFBF, sizeof lines);
  for (const struct entry *e = entries; e->f; e++)
    for (int way = 0; way < 4; way++) {
      fflush(stdout);
      low = way / 2;
      pid_t child = fork();
      if (child == 0) one(e, way % 2);
      int status = 0;
      waitpid(child, &status, 0);
      if (WIFSIGNALED(status)) {
        fprintf(stderr, "function %d died by signal %d, which was not caught\n", e->number, WTERMSIG(status));
        return 1;
      }
      if (WEXITSTATUS(status) == FAULT) printf("%d signal %d at %p\n", e->number, fault->signal, (void *)fault->address);
      else if (WEXITSTATUS(status) == 42) printf("%d released what is not to be released\n", e->number);
      else if (WEXITSTATUS(status) == 43) printf("%d leak\n", e->number);
      else if (WEXITSTATUS(status) == 44) printf("%d wrote beside an object\n", e->number);
      else if (WEXITSTATUS(status)) printf("%d exit %d\n", e->number, WEXITSTATUS(status));
      else printf("%d ok\n", e->number);
    }
  return 0;
}
`
