package frontend

import "github.com/puffball1567/koichiro/internal/share"

// ServeOption is the argument that makes koichiro-c answer requests on standard input until it ends.
// It first writes a Greeting. A Request, a Greeting and a Reply are each a line of JSON, and Size
// bytes follow a Reply.
const ServeOption = "--serve"

// Greeting says what answers.
type Greeting struct {
	Version string // of koichiro-c
	Clang   string // the version of clang
	Err     string // why no file can be read
}

// What a Request can ask for.
const (
	WantDescription = "description" // what the functions do, for every check
	WantEffects     = "effects"     // only the facts of the configured checks
	WantDump        = "dump"        // the lowered statements as text
)

// Request asks for one file.
type Request struct {
	Path   string
	Args   []string // for the compiler
	Want   string
	Shared share.Contracts // what other files declare
}

// Reply is the answer to a Request.
type Reply struct {
	Refused    bool
	Message    string   // why it was refused
	Prototypes []string // the functions declared and not defined, by identity
	Size       int      // of the description or the dump that follows
}
