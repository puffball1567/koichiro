package main

import (
	"bufio"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/puffball1567/koichiro/internal/asm"
)

//go:embed harness.c harness.h state.h x86.S arm64.S
var harness embed.FS

const batchSize = 500

var patience = 60 * time.Second // for one instruction

// Machine is what the harness says of the processor.
type Machine struct {
	VectorBytes int
	Level       int
	Page        int
}

type builder struct {
	dir, clang string
	target     asm.Target
	program    string // a name of its own for each batch: Windows may still hold the one before
}

// Run executes the cases and compares their claims. The results are in the order of the cases.
func Run(cases []Case, target asm.Target, clang string) ([]Result, Machine, error) {
	var machine Machine
	path, err := exec.LookPath(clang)
	if err != nil {
		return nil, machine, err
	}
	dir, err := os.MkdirTemp("", "koichiro-asm")
	if err != nil {
		return nil, machine, err
	}
	defer os.RemoveAll(dir)
	b := builder{dir: dir, clang: path, target: target}
	if err := b.prepare(); err != nil {
		return nil, machine, err
	}

	results := make([]Result, len(cases))
	plans := make([]plan, len(cases))
	var ready []int
	for i, c := range cases {
		results[i] = Result{Text: c.Form.Text, Wrong: c.Wrong}
		if reason, out := leftOut(target.Arch, c.Form); out {
			results[i].Status, results[i].Reason = LeftOut, reason
			continue
		}
		if c.Effects.Flow != asm.Next {
			results[i].Status, results[i].Reason = LeftOut, "it is claimed to go elsewhere"
			continue
		}
		p, err := makePlan(c, target)
		if err != nil {
			results[i].Status, results[i].Reason = NotRun, err.Error()
			continue
		}
		plans[i] = p
		ready = append(ready, i)
	}
	for len(ready) > 0 {
		batch := ready[:min(batchSize, len(ready))]
		ready = ready[len(batch):]
		b.program = fmt.Sprintf("harness%d.exe", len(ready))
		batch, err := b.build(cases, plans, batch, results)
		if err != nil {
			return nil, machine, err
		}
		if len(batch) == 0 {
			continue
		}
		if err := b.run(cases, plans, batch, results, &machine); err != nil {
			return nil, machine, err
		}
	}
	return results, machine, nil
}

func (b builder) file(name string) string { return filepath.Join(b.dir, name) }

func (b builder) compile(args ...string) ([]byte, error) {
	cmd := exec.Command(b.clang, args...)
	cmd.Dir = b.dir
	return cmd.CombinedOutput()
}

// prepare compiles the harness itself.
func (b builder) prepare() error {
	files, err := harness.ReadDir(".")
	if err != nil {
		return err
	}
	for _, f := range files {
		data, err := harness.ReadFile(f.Name())
		if err != nil {
			return err
		}
		if err := os.WriteFile(b.file(f.Name()), data, 0o644); err != nil {
			return err
		}
	}
	state := "x86.S"
	if b.target.Arch == asm.ARM64 {
		state = "arm64.S"
	}
	for _, args := range [][]string{
		{"-O1", "-c", "harness.c", "-o", "harness.o"},
		{"-c", state, "-o", "state.o"},
	} {
		if out, err := b.compile(args...); err != nil {
			return fmt.Errorf("clang %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	return nil
}

// extensions make the assembler accept as much as it knows. It says which of the lines it does not
// know, and those are taken out: the last architecture that is left counts.
var extensions = []string{
	".arch armv8.2-a", ".arch armv8.6-a", ".arch armv8.9-a", ".arch armv9-a", ".arch armv9.4-a", ".arch armv9.5-a",
	".arch_extension crc", ".arch_extension crypto", ".arch_extension aes", ".arch_extension sha2",
	".arch_extension sha3", ".arch_extension sm4", ".arch_extension fp", ".arch_extension simd",
	".arch_extension lse", ".arch_extension lse128", ".arch_extension rdm", ".arch_extension fp16",
	".arch_extension fp16fml", ".arch_extension dotprod", ".arch_extension rcpc", ".arch_extension rcpc3",
	".arch_extension bf16", ".arch_extension i8mm", ".arch_extension flagm", ".arch_extension sb",
	".arch_extension ssbs", ".arch_extension predres", ".arch_extension memtag", ".arch_extension pauth",
	".arch_extension rng", ".arch_extension ls64", ".arch_extension mops", ".arch_extension cssc",
	".arch_extension sve", ".arch_extension sve2", ".arch_extension sve2p1", ".arch_extension sve2-aes",
	".arch_extension sve2-sha3", ".arch_extension sve2-sm4", ".arch_extension sve2-bitperm",
	".arch_extension f32mm", ".arch_extension f64mm",
}

var assemblerError = regexp.MustCompile(`(?m)^(?:.*[/\\])?items\.s:(\d+):\d+: error: (.*)$`)

// build assembles and links a batch, and returns those of it that the assembler accepts.
func (b builder) build(cases []Case, plans []plan, batch []int, results []Result) ([]int, error) {
	prologue := extensions
	if b.target.Arch == asm.X8664 {
		prologue = nil
	}
	rejected := map[string]bool{}
	for {
		text, owner := b.assembly(cases, batch, prologue, rejected)
		if err := os.WriteFile(b.file("items.s"), []byte(text), 0o644); err != nil {
			return nil, err
		}
		out, err := b.compile("-c", "items.s", "-o", "items.o")
		if err == nil {
			break
		}
		progress := false
		bad := map[int]string{}
		for _, m := range assemblerError.FindAllStringSubmatch(strings.ReplaceAll(string(out), "\r", ""), -1) {
			line, _ := strconv.Atoi(m[1])
			if line < 1 || line > len(owner) {
				continue
			}
			switch o := owner[line-1]; {
			case o.extension != "":
				rejected[o.extension] = true
				progress = true
			case o.item >= 0:
				bad[o.item] = m[2]
				progress = true
			}
		}
		if !progress {
			return nil, fmt.Errorf("assembling: %v\n%s", err, out)
		}
		var rest []int
		for _, i := range batch {
			if reason, ok := bad[i]; ok {
				results[i].Status, results[i].Reason = NotAssembled, reason
				continue
			}
			rest = append(rest, i)
		}
		batch = rest
	}
	if len(batch) == 0 {
		return nil, nil
	}

	var c strings.Builder
	c.WriteString("#include \"harness.h\"\n")
	for n := range batch {
		fmt.Fprintf(&c, "void kx_code_%d(void);\n", n)
		if b.target.Arch == asm.ARM64 {
			fmt.Fprintf(&c, "void kx_other_%d(void);\n", n)
		}
	}
	c.WriteString("const struct kx_item kx_items[] = {\n")
	for n, i := range batch {
		other := "0"
		if b.target.Arch == asm.ARM64 {
			other = fmt.Sprintf("kx_other_%d", n)
		}
		fmt.Fprintf(&c, "    %s,\n", plans[i].initializer(b.target.Arch, fmt.Sprintf("kx_code_%d", n), other))
	}
	fmt.Fprintf(&c, "};\nconst int kx_item_count = %d;\n", len(batch))
	if err := os.WriteFile(b.file("items.c"), []byte(c.String()), 0o644); err != nil {
		return nil, err
	}
	args := []string{"items.c", "items.o", "harness.o", "state.o", "-o", b.program}
	if b.target.OS == asm.Windows {
		args = append(args, "-fuse-ld=lld")
	}
	if out, err := b.compile(args...); err != nil {
		return nil, fmt.Errorf("linking: %v\n%s", err, out)
	}
	return batch, nil
}

// lineOwner is what a line of the assembly belongs to.
type lineOwner struct {
	extension string
	item      int
}

func (b builder) assembly(cases []Case, batch []int, prologue []string, rejected map[string]bool) (string, []lineOwner) {
	var s strings.Builder
	var owner []lineOwner
	put := func(o lineOwner, line string) {
		s.WriteString(line + "\n")
		owner = append(owner, o)
	}
	none := lineOwner{item: -1}
	symbol := ""
	if b.target.OS == asm.Darwin {
		symbol = "_"
	}
	for _, line := range prologue {
		if !rejected[line] {
			put(lineOwner{line, -1}, line)
		}
	}
	put(none, ".text")
	for n, i := range batch {
		form := cases[i].Form
		copies := [][2]string{{"kx_code_", "jmp " + symbol + "kx_save"}}
		if b.target.Arch == asm.ARM64 {
			copies = [][2]string{{"kx_code_", "b " + symbol + "kx_save_x27"}, {"kx_other_", "b " + symbol + "kx_save_x28"}}
		}
		for _, c := range copies {
			name := fmt.Sprintf("%s%s%d", symbol, c[0], n)
			put(none, ".p2align 4")
			put(none, ".globl "+name)
			put(none, name+":")
			if form.Dialect == asm.Intel || form.Dialect == asm.MASM {
				put(none, ".intel_syntax noprefix")
			}
			put(lineOwner{item: i}, strings.ReplaceAll(form.Text, "\n", " "))
			if form.Dialect == asm.Intel || form.Dialect == asm.MASM {
				put(none, ".att_syntax prefix")
			}
			put(none, c[1])
		}
	}
	if b.target.OS == asm.Linux {
		put(none, `.section .note.GNU-stack,"",%progbits`)
	}
	return s.String(), owner
}

// observation is what the harness writes for an instruction.
type observation struct {
	Item  int
	Trace []struct {
		State                  int
		In, Out, Memory, After []string
	}
	Completed, Illegal, Arithmetic, Protection, Alignment, Other int
	Elsewhere, Impossible                                        bool
	Changed, Depends, Kept, Unsteady                             map[string]string
	MemoryChanged, MemoryDepends                                 [][3]int
	Access                                                       []struct {
		Window  int
		Offset  int64
		Address string
	}
	Stack []int64
}

// run executes a batch. Where the harness itself does not survive an instruction, it is started again
// with the one after it.
func (b builder) run(cases []Case, plans []plan, batch []int, results []Result, machine *Machine) error {
	for from := 0; from < len(batch); {
		next, err := b.runFrom(from, machine, func(o observation) {
			i := batch[o.Item]
			judge(&results[i], cases[i], plans[i], o, b.target, *machine)
		})
		if next < len(batch) && err == nil {
			err = errors.New("it ended early")
		}
		if err == nil {
			return nil
		}
		if machine.VectorBytes == 0 {
			return fmt.Errorf("the harness does not start: %w", err)
		}
		if next >= len(batch) {
			return fmt.Errorf("the harness: %w", err)
		}
		r := &results[batch[next]]
		r.Status = Fails
		r.Findings = []Finding{{Broke, fmt.Sprintf("the process does not survive it: %v", err)}}
		from = next + 1
	}
	return nil
}

func (b builder) runFrom(from int, machine *Machine, each func(observation)) (next int, err error) {
	name := b.file(b.program)
	cmd := exec.Command(name, strconv.Itoa(from))
	if limit, err := exec.LookPath("prlimit"); err == nil { // no core dump, should it die by a signal
		cmd = exec.Command(limit, "--core=1:1", name, strconv.Itoa(from))
	}
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return from, err
	}
	if err := cmd.Start(); err != nil {
		return from, err
	}
	late := false
	timer := time.AfterFunc(patience, func() { cmd.Process.Kill() })
	next = from
	in := bufio.NewReaderSize(out, 1<<20)
	for {
		line, readErr := in.ReadBytes('\n')
		if readErr != nil {
			break // what is left is not a whole line
		}
		if !timer.Reset(patience) {
			late = true
		}
		if strings.HasPrefix(string(line), `{"vectorBytes"`) {
			if err = json.Unmarshal(line, machine); err != nil {
				break
			}
			continue
		}
		var o observation
		if err = json.Unmarshal(line, &o); err != nil {
			break
		}
		if o.Item != next {
			err = fmt.Errorf("item %d in place of %d", o.Item, next)
			break
		}
		each(o)
		next++
	}
	if !timer.Stop() {
		late = true
	}
	if err != nil {
		cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	switch {
	case err != nil:
		return next, err
	case late:
		return next, fmt.Errorf("no result after %v", patience)
	}
	return next, waitErr
}

func writeJSON(path string, results []Result) error {
	data, err := json.MarshalIndent(struct {
		System, Processor string
		Results           []Result
	}{runtime.GOOS, runtime.GOARCH, results}, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
